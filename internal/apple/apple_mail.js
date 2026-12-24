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
            a.emailAddresses().some(e => e.toLowerCase() === request.account));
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
                if (!d) { result.missingDates = true; continue; }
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
            if (request.to && !msg.toRecipients.address().some(addr => contains(addr, request.to))) continue;
            const subject = msg.subject() || "";
            const sender = msg.sender() || "";
            if (request.query && !contains(subject, request.query) && !contains(sender, request.query)) {
                stage = "search";
                if (!contains(msg.content(), request.query)) continue;
            }
            const date = msg.dateReceived();
            if (!date && !isFull) return failure("changed");
            const row = {uid, subject, from:sender, isRead:msg.readStatus(), flagged:msg.flaggedStatus(),
                receivedDateTime:date ? date.toISOString() : null, internetMessageId:msg.messageId() || ""};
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
