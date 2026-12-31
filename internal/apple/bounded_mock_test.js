// Offline JXA logic check. No Application or Apple Events exist in this process.
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');
const source = fs.readFileSync(__dirname + '/apple_mail.js', 'utf8');
const context = vm.createContext({ObjC:{import(){}}, console});
vm.runInContext(source,context);
const scan = context.boundedScan;
function fixture(count, hooks={}) {
    const inspected = new Set();
    let bodies=0;
    const rows = Array.from({length:count}, (_,i) => {
        const data = {uid:i+1,read:false,flagged:false,mid:`<m${i+1}@example.org>`};
        const touch = () => inspected.add(data.uid);
        return {data, exists:()=>true,
            id:()=>{touch(); return data.uid;},
            readStatus:()=>{touch();return data.read;},
            flaggedStatus:()=>{touch();return data.flagged;},
            dateReceived:()=>{touch();return new Date('2026-12-23T12:00:00Z');},
            messageId:()=>{touch();return data.mid;},
            subject:()=>{touch();return 'Synthetic';}, sender:()=>{touch();return 'sender@example.org';},
            allHeaders:()=>{touch();if(hooks.header) hooks.header(data,rows);return `Message-ID: ${data.mid}\r\nFrom: sender@example.org\r\nTo: recipient@example.org\r\nSubject: Synthetic\r\n\r\n`;},
            toRecipients:{address:()=>['recipient@example.org'],name:()=>['Recipient Name']},
            mailAttachments:{length:0},
            content:()=>{bodies++;if(hooks.body) return hooks.body();throw Error('body forbidden');},
            source:()=>{throw Error('source forbidden');}
        };
    });
    const messages = new Proxy({}, {get(_,key) {
        if(key==='length') return rows.length;
        if(key==='byId') return uid=>rows.find(r=>r.data.uid===uid) || {exists:()=>false};
        if(/^\d+$/.test(key)) return rows[Number(key)];
        throw Error('bulk metadata forbidden: '+String(key));
    }});
    return {messages,rows,inspected,bodies:()=>bodies};
}
function run(f,req={}) {
 return scan(f.messages,Object.assign({scanLimit:50,noBody:true},req),{ok:true,results:[]});
}
{
 const f=fixture(100); const r=run(f);
 assert.equal(r.ok,true);assert.equal(r.scanned,50);assert.equal(f.inspected.size,50);
 assert.equal(r.results.length,50);assert.equal(r.truncated,true);assert.equal(f.bodies(),0);
 assert.match(r.warning,/collection order/);
}
for(const seedUID of [1,50,100]) {
 const f=fixture(100);const r=run(f,{seedUID});
 assert.equal(r.scanned,50);assert.equal(f.inspected.size,50);
 assert.equal(r.results.filter(x=>x.uid===seedUID).length,1);
}
{
 const f=fixture(100);const r=run(f,{seedUID:100,scanLimit:1,subject:'not matching'});
 assert.equal(r.results.length,1);assert.equal(r.results[0].uid,100);assert.equal(f.inspected.size,1);
}
{
 const f=fixture(3);const r=run(f,{query:'absent',hasAttachment:true});
 assert.equal(r.ok,true);assert.equal(r.scanned,3);assert.equal(r.truncated,false);
 assert.equal(r.results.length,0);assert.equal(f.bodies(),0);
}
{
 const f=fixture(3);const r=run(f,{hasAttachment:true,to:'recipient'});
 assert.equal(r.results[0].hasAttachments,false);assert.match(r.results[0].headers,/Message-ID/);
}
for(const kind of ['read','flagged','mid']) {
 const f=fixture(3,{header:data=>{data[kind] = kind==='mid' ? '<replacement>' : true;}});
 assert.equal(run(f).code,'changed');
}
{
 const f=fixture(3,{header:(data,rows)=>{if(data.uid===2) rows[0].data.flagged=true;}});
 assert.equal(run(f).code,'changed');
}
{
 const f=fixture(3,{header:()=>{throw Error('unavailable');}}); const r=run(f);
 assert.equal(r.ok,true);assert.equal(r.results.length,0);assert.equal(r.scanned,3);assert.match(r.warning,/unavailable/);
}
{
 const f=fixture(3);const r=run(f,{seedUID:100});assert.equal(r.scanned,3);assert.equal(r.results.length,3);
}
for(const scanLimit of [0,10001,1.5]) assert.equal(run(fixture(2),{scanLimit}).ok,false);
console.log('bounded JXA mock: cap, anchor, header-only, attachment counts, filters and state guards passed');
for (const body of [()=>null, ()=>'', ()=>{throw Error('not synced')}]) {
    const f=fixture(3,{body});
    const r=run(f,{noBody:false,query:'absent'});
    assert.equal(r.results.length,0);
    assert.match(r.warning,/text was unavailable/);
    assert.equal(r.scanned,3);
}
{
    const f=fixture(3,{body:()=>{throw {errorNumber:-1743}}});
    assert.throws(()=>run(f,{noBody:false,query:'unrelated'}),e=>e.errorNumber===-1743);
}

// Recipient matching belongs to Go's parsed headers, never another Apple Event.
{
 const f=fixture(1);
 f.rows[0].toRecipients.address=()=>{throw Error('recipient getter forbidden');};
 assert.equal(run(f,{to:'Recipient Name'}).results.length,1);
}
for (const invalid of [null,new Date(NaN)]) {
 const f=fixture(1);f.rows[0].dateReceived=()=>invalid;
 const r=run(f);assert.equal(r.results.length,1);assert.equal(r.warning,'');
 assert.equal(r.results[0].receivedDateTime,null);
 const filtered=run(f,{subject:'unrelated',after:'2026-01-01'});
 assert.equal(filtered.results.length,0);assert.equal(filtered.warning,'');
 const bounded=run(f,{after:'2026-01-01'});
 assert.equal(bounded.results.length,0);assert.match(bounded.warning,/no received date/);
}
// Exercise run() with mock Foundation and Application only; never real JXA.
function bridge(request, accounts) {
 const ctx=vm.createContext({ObjC:{import(){},unwrap:x=>x},
  $:{NSFileHandle:{fileHandleWithStandardInput:{readDataToEndOfFile:''}},
   NSString:{alloc:{initWithDataEncoding:()=>JSON.stringify(request)}},NSUTF8StringEncoding:4},
  Application:()=>({running:()=>true,accounts:()=>accounts})});
 vm.runInContext(source,ctx);return JSON.parse(ctx.run());
}
{
 const acct={emailAddresses:()=>['synthetic@yahoo.com'],enabled:()=>true,
  serverName:()=> 'imap.mail.yahoo.com',port:()=>993,usesSsl:()=>true,id:()=> 'native'};
 const r=bridge({action:'auth.status',account:'synthetic@yahoo.com'},
  [{emailAddresses:()=>null},{emailAddresses:()=>undefined},
   {emailAddresses:()=>[null,42,'other@example.org']},acct]);
 assert.equal(r.ok,true);
 const msg={exists:()=>true,id:()=>1,subject:()=> 'Synthetic',sender:()=> 'sender@example.org',
  dateReceived:()=>new Date(NaN),readStatus:()=>false,flaggedStatus:()=>false,
  messageId:()=>'<synthetic>',source:()=> 'Subject: Synthetic\r\n\r\nbody'};
 const messages={id:()=>[1],dateReceived:()=>[new Date(NaN)],byId:()=>msg};
 acct.mailboxes=()=>[{name:()=> 'INBOX',messages}];
 const req={action:'mail.list',account:'synthetic@yahoo.com',folder:'INBOX',top:1};
 const list=bridge(req,[acct]);assert.equal(list.ok,true);assert.equal(list.missingDates,true);
 const get=bridge(Object.assign({},req,{action:'mail.get',ids:[1]}),[acct]);
 assert.equal(get.ok,true);assert.equal(get.results[0].receivedDateTime,null);
 msg.dateReceived=()=>new Date('2026-12-23T12:00:00Z');
 messages.dateReceived=()=>[msg.dateReceived()];
 msg.toRecipients={address:()=>{throw Error('not downloaded');},name:()=>null};
 const unavailable=bridge(Object.assign({},req,{to:'recipient'}),[acct]);
 assert.equal(unavailable.ok,true);assert.equal(unavailable.results.length,0);
 assert.match(unavailable.warning,/recipient metadata/);
 msg.toRecipients.address=()=>{throw {errorNumber:-1743};};
 assert.equal(bridge(Object.assign({},req,{to:'recipient'}),[acct]).code,'denied');
}

for (const recipient of ['unrelated', 'Recipient Name', 'recipient@example.org', 'unavailable', 'denied']) {
 const f=fixture(1,{body:()=> 'body needle'});
 if (recipient==='unavailable') f.rows[0].toRecipients.address=()=>{throw Error('unavailable');};
 if (recipient==='denied') {
  f.rows[0].toRecipients.address=()=>{throw {errorNumber:-1743};};
  assert.throws(()=>run(f,{to:recipient,noBody:false,query:'needle'}),e=>e.errorNumber===-1743);
  assert.equal(f.bodies(),0);continue;
 }
 const r=run(f,{to:recipient,noBody:false,query:'needle'});
 const match=['Recipient Name','recipient@example.org'].includes(recipient);
 assert.equal(f.bodies(),match ? 1:0);assert.equal(r.results.length,match ? 1:0);
 if(recipient==='unavailable') assert.match(r.warning,/recipient metadata/);
 else assert.equal(r.warning,'');
}
console.log('Apple robustness mock: null accounts, invalid dates, filtered undated rows, recipient guards passed');

for (const names of [null,undefined,[null,undefined,'Recipient Name']]) {
 const f=fixture(1,{body:()=> 'needle'});
 f.rows[0].toRecipients.name=()=>names;
 const r=run(f,{to:'Recipient Name',noBody:false,query:'needle'});
 assert.equal(r.results.length,Array.isArray(names)?1:0);assert.equal(r.warning,'');
}
