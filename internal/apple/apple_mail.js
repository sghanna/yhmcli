// JavaScript for Automation. A single read-only Apple Events session with Mail.
// User input is JSON on stdin, never script text. Return only the requested account.
ObjC.import("Foundation");

function run() {
    const input = $.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile;
    const request = JSON.parse(ObjC.unwrap($.NSString.alloc.initWithDataEncoding(input, $.NSUTF8StringEncoding)));
    const failure = code => JSON.stringify({ok: false, code: code});
    const mail = Application("com.apple.mail");
    if (!mail.running()) return failure("closed");
    let stage = "account";
    try {
        const matches = mail.accounts().filter(a =>
            (a.emailAddresses() || []).some(e => typeof e === 'string' && e.toLowerCase() === request.account));
        if (matches.length !== 1) return failure("ambiguous");
        const acct = matches[0];
        if (!acct.enabled() || acct.serverName().toLowerCase() !== "imap.mail.yahoo.com" ||
            acct.port() !== 993 || !acct.usesSsl()) return failure("settings");
        const identity = acct.id();
        if (!identity || (request.accountId && request.accountId !== identity)) return failure("stale");
        const result = {ok: true, account: request.account, accountId: identity, results: []};
        if (["auth.status", "auth.list", "whoami"].includes(request.action)) return JSON.stringify(result);

        stage = "folder";
        const roles = {inbox:["inbox"], drafts:["draft", "drafts"], sent:["sent","sent messages"],
            deleteditems:["trash","deleted messages"], junkemail:["bulk mail","junk","spam"], archive:["archive"]};
        function resolve(boxes, label, role) {
            const found = boxes.filter(m => role ? roles[role].includes(m.name().toLowerCase()) :
                m.name() === label || (label.toUpperCase() === "INBOX" && m.name().toUpperCase() === "INBOX"));
            if (found.length !== 1) throw new Error("folder");
            return found[0];
        }
        if (request.action === "mail.folders.list") {
            function visit(box, prefix) {
                const name = box.name();
                if (name.includes("/")) throw new Error("folder");
                const id = prefix + name;
                result.results.push({id, displayName: name});
                if (!request.role) box.mailboxes().forEach(child => visit(child, id + "/"));
            }
            if (request.role) visit(resolve(acct.mailboxes(), "", request.role), "");
            else acct.mailboxes().forEach(box => visit(box, ""));
            return JSON.stringify(result);
        }
        let box = acct;
        if (request.role) box = resolve(acct.mailboxes(), "", request.role);
        else for (const label of request.folder.split("/")) box = resolve(box.mailboxes(), label, null);
        result.folder = request.role ? box.name() : request.folder;
        if (request.cursorFolder && request.cursorFolder !== result.folder) return failure("stale");
        stage = "metadata";
        const messages = box.messages;
        if (request.action === "mail.scan") return JSON.stringify(boundedScan(messages, request, result));
        const fold = value => (value || "").toLowerCase();
        const contains = (text, query) => !query || fold(text).includes(fold(query));
        const isFull = !!request.ids;
        let ids;
        if (isFull) {
            const members = new Set(messages.id());
            ids = request.ids.filter(id => members.has(id));
        } else {
            // Use Mail's bulk metadata queries. Check IDs across the snapshot so
            // a sync cannot silently shift a filter onto a different message.
            const start = messages.id();
            const received = messages.dateReceived();
            const seen = request.unread ? messages.readStatus() : null;
            const starred = request.flagged ? messages.flaggedStatus() : null;
            const senders = request.sender ? messages.sender() : null;
            const subjects = request.subject ? messages.subject() : null;
            const end = messages.id();
            if (start.length !== end.length || start.some((id,i) => id !== end[i]))
                return failure("changed");
            const candidates = [];
            for (let i = 0; i < start.length; i++) {
                if ((seen && seen[i]) || (starred && !starred[i]) ||
                    (senders && !contains(senders[i], request.sender)) ||
                    (subjects && !contains(subjects[i], request.subject))) continue;
                const d = received[i];
                if (!validDate(d)) { result.missingDates = true; continue; }
                const local = new Date(d.getTime() - d.getTimezoneOffset()*60000).toISOString().slice(0,10);
                if ((request.after && local < request.after) || (request.before && local >= request.before)) continue;
                candidates.push({uid:start[i], date:d.getTime()});
            }
            candidates.sort((a,b) => (request.oldest ? 1 : -1) * (a.date-b.date || a.uid-b.uid));
            const index = request.cursor ? candidates.findIndex(x => x.uid === request.cursor) : -1;
            if (request.cursor && index < 0) return failure("stale");
            ids = candidates.slice(index + 1).map(x => x.uid);
        }
        for (const uid of ids) {
            stage = "metadata";
            const msg = messages.byId(uid);
            if (!msg.exists() || msg.id() !== uid) {
                if (isFull) continue;
                return failure("changed");
            }
            if (request.to) {
                try { if (!recipientMatches(msg, request.to)) continue; }
                catch (error) {
                    if (Number(error.errorNumber) === -1743) throw error;
                    result.warning = "Some recipient metadata was unavailable.";
                    continue;
                }
            }
            const subject = msg.subject() || "";
            const sender = msg.sender() || "";
            if (request.query && !contains(subject, request.query) && !contains(sender, request.query)) {
                stage = "search";
                if (!contains(msg.content(), request.query)) continue;
            }
            const date = msg.dateReceived();
            if (!validDate(date) && !isFull) return failure("changed");
            const row = {uid, subject, from:sender, isRead:msg.readStatus(), flagged:msg.flaggedStatus(),
                receivedDateTime:validDate(date) ? date.toISOString() : null, internetMessageId:msg.messageId() || ""};
            if (isFull) {
                stage = "source";
                row.source = msg.source();
                if (!row.source && request.action !== "mail.batch") return failure("source");
            }
            result.results.push(row);
            if (result.results.length === request.top) break;
        }
        return JSON.stringify(result);
    } catch (error) {
        return failure(Number(error.errorNumber) === -1743 ? "denied" : stage);
    }
}

// The bounded branch deliberately never calls collection-wide metadata getters.
// Mail collection order is not assumed to be chronological. A partial window is
// reported as truncated; the caller sorts only the inspected window.
function boundedScan(messages, request, result) {
    const fail = code => ({ok:false, code});
    const limit = request.scanLimit;
    if (!Number.isInteger(limit) || limit < 1 || limit > 10000 || request.ids || request.cursor)
        return fail("metadata");
    const total = messages.length;
    if (!Number.isInteger(total) || total < 0) return fail("metadata");
    const snapshots = [];
    const visited = new Set();
    const warnings = new Set();
    const contains = (text, query) => !query || String(text || "").toLowerCase().includes(String(query).toLowerCase());
    const validUID = uid => Number.isSafeInteger(uid) && uid > 0;
    function state(msg) {
        const uid = msg.id();
        const read = msg.readStatus();
        const flagged = msg.flaggedStatus();
        const date = msg.dateReceived();
        const stamp = validDate(date) ? date.toISOString() : null;
        const mid = msg.messageId() || "";
        const subject = msg.subject() || "";
        const sender = msg.sender() || "";
        if (!validUID(uid) || typeof read !== "boolean" || typeof flagged !== "boolean")
            throw new Error("invalid metadata");
        return {uid, isRead:read, flagged, receivedDateTime:stamp,
            internetMessageId:mid, subject, from:sender};
    }
    function unchanged(msg, before) {
        return msg.exists() && JSON.stringify(state(msg)) === JSON.stringify(before);
    }
    function inspect(msg, expected, anchor) {
        if (!msg.exists()) return "changed";
        const before = state(msg);
        if (expected !== null && before.uid !== expected) return "changed";
        if (visited.has(before.uid)) return anchor ? "changed" : null;
        // Only visited messages can have their headers, recipients or counts read.
        visited.add(before.uid);
        snapshots.push(before);
        let row = Object.assign({}, before);
        let available = true;
        try {
            row.headers = msg.allHeaders();
            if (typeof row.headers !== "string" || !row.headers.trim()) {
                available = false; warnings.add("Some message headers were unavailable.");
            }
            if (request.hasAttachment) {
                const count = msg.mailAttachments.length;
                if (!Number.isInteger(count) || count < 0) {
                    available = false; warnings.add("Some attachment metadata was unavailable.");
                } else row.hasAttachments = count > 0;
            }
        } catch (error) {
            if (Number(error.errorNumber) === -1743) throw error;
            available = false; warnings.add("Some message metadata was unavailable.");
        }
        let keep = available;
        if (!anchor) {
            if ((request.unread && before.isRead) || (request.flagged && !before.flagged) ||
                !contains(before.from,request.sender) || !contains(before.subject,request.subject)) keep = false;
            if (keep && !before.receivedDateTime && (request.after || request.before)) {
                keep = false; warnings.add("Some messages had no received date.");
            } else if (keep && before.receivedDateTime) {
                const d = new Date(before.receivedDateTime);
                const local = new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,10);
                if ((request.after && local < request.after) || (request.before && local >= request.before)) keep = false;
            }
            if (keep && request.query && !contains(before.subject,request.query) && !contains(before.from,request.query)) {
                if (request.noBody) keep = false;
                else {
                    // Header-only recipient matching is performed by Go. Before
                    // accessing content, retain a narrow recipient metadata gate.
                    if (request.to) {
                        try { if (!recipientMatches(msg, request.to)) keep = false; }
                        catch (error) {
                            if (Number(error.errorNumber) === -1743) throw error;
                            keep = false; warnings.add("Some recipient metadata was unavailable.");
                        }
                    }
                    let text;
                    try { if (keep) text = msg.content(); }
                    catch (error) { if (Number(error.errorNumber) === -1743) throw error; }
                    if (keep && (typeof text !== "string" || !text.length)) {
                        keep = false;
                        warnings.add("Some message text was unavailable.");
                    } else if (keep && !contains(text, request.query)) keep = false;
                }
            }
        }
        // Even filtered and unavailable rows must pass the same state guard.
        if (!unchanged(msg,before)) return "changed";
        if (keep) result.results.push(row);
        return null;
    }
    if (request.seedUID !== undefined) {
        if (!validUID(request.seedUID)) return fail("metadata");
        const seed = messages.byId(request.seedUID);
        if (seed.exists()) {
            const error = inspect(seed,request.seedUID,true);
            if (error) return fail(error);
        }
    }
    for (let i=0; i<total && visited.size<limit; i++) {
        const msg = messages[i];
        // Read identity once to avoid inspecting an anchor twice. No other
        // distinct message is inspected after the cap has been reached.
        if (!msg.exists()) return fail("changed");
        const id = msg.id();
        if (!validUID(id)) return fail("metadata");
        if (visited.has(id)) {
            if (id !== request.seedUID) return fail("changed");
            continue;
        }
        const error = inspect(msg,id,false);
        if (error) return fail(error);
    }
    if (messages.length !== total) return fail("changed");
    // Check every inspected message again after the complete scan, including
    // filtered rows. This detects changes between individual reads too.
    for (const before of snapshots) {
        if (!unchanged(messages.byId(before.uid),before)) return fail("changed");
    }
    result.scanned = visited.size;
    result.truncated = total > visited.size;
    if (result.truncated) warnings.add("Scan limit reached; inspected Mail collection order, not the entire folder.");
    result.warning = Array.from(warnings).join(" ");
    return result;
}

function validDate(date) {
    return date && typeof date.getTime === "function" && !isNaN(date.getTime());
}
function recipientMatches(msg, query) {
    const contains = value => String(value || "").toLowerCase().includes(String(query).toLowerCase());
    const recipients = msg.toRecipients;
    return (recipients.address() || []).some(contains) || (recipients.name() || []).some(contains);
}
