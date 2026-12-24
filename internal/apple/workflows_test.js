// A fictional mailbox for the documented assistant workflows. The VM has no
// Application binding. Any attempted access to a body or file is a test failure.
const fs = require('fs'), vm = require('vm');
const req = JSON.parse(fs.readFileSync(0, 'utf8'));
const ctx = vm.createContext({ObjC: {import(){}}});
vm.runInContext(fs.readFileSync(__dirname + '/apple_mail.js', 'utf8'),ctx);
const me='me@example.org', shop='shop@example.org', pal='lee@example.org';
const folders = {
    INBOX: [
        [1, 'Invoice', shop, me, '', '', true, false],
        [2, 'Lunch', pal, me, 'jo@example.org', '', false, false],
        [3, 'Lunch', 'other@example.org', me, '', '', false, true],
        [4, 'Re: Lunch', pal, me, '', '6', false, true],
        [5, 'Question', pal, me, '', '', false, true]
    ],
    Sent: [[6,'Re: Lunch',me,pal,'','2',false,true]],
    Archive: [[7,'Receipt',shop,me,'','1',true,true]]
};
const mid = uid => '<m'+uid+'@example.org>';
const messages = folders[req.folder].map(([uid,sub,from,to,cc,parent,file,read])=>{
    const headers = ['Message-ID: '+mid(uid),'Subject: '+sub,'From: '+from,'To: '+to];
    if (cc) headers.push('Cc: '+cc);
    if (parent) headers.push('In-Reply-To: '+mid(parent));
    return {id:()=>uid, exists:()=>true, subject:()=>sub, sender:()=>from,
        flaggedStatus:()=>false, readStatus:()=>read, messageId:()=>mid(uid),
        dateReceived:()=>new Date(Date.UTC(2026,11,21,uid===4?12:uid)),
        allHeaders:()=>headers.join('\r\n')+'\r\n\r\n',
        mailAttachments:{length:file?1:0}, toRecipients:{address:()=>[to]},
        content:()=>{throw Error('unexpected body')},source:()=>{throw Error('unexpected source')}};
});
messages.byId = key=>messages.find(m=>m.id()===key) || {exists:()=>false};
const result = ctx.boundedScan(messages,req,{ok:true, account:req.account,accountId:'fixture', folder:req.folder,results:[]});
process.stdout.write(JSON.stringify(result));
