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
            toRecipients:{address:()=>['recipient@example.org']},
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
