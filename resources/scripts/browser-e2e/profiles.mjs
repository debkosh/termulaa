// Profiles: made, listed, used by several agents, apart from each other, on one page.
import fs from 'fs';
import { execFileSync } from 'child_process';
import { setup } from './common.mjs';

const t = await setup('profiles', 17395, 18101), { ok, sleep, until, agent, login, cli } = t;
await t.run(async () => {
 const a=await agent('aaa','assets');
 const pa=await a.contexts()[0].newPage(); await pa.goto('http://localhost:18101/home');
 const c=await agent('ccc','other'); ok('agent B does not see A tab',c.contexts()[0].pages().length===0,c.contexts()[0].pages().length);
 const pc=await c.contexts()[0].newPage(); await pc.goto('http://localhost:18101/home'); ok('both work',await pc.textContent('#who')==='signed out');
 const [m1,m2x]=await Promise.all([Promise.all([1,2,3].map(()=>c.contexts()[0].newPage())),Promise.all([1,2].map(()=>a.contexts()[0].newPage()))]); await Promise.all([...m1,...m2x].map(p=>p.close())); ok('tabs opened at once',true);
 ok('A sees one tab',a.contexts()[0].pages().length===1);
 const phone=await t.phone(()=>{const m=window.matchMedia;window.matchMedia=q=>q.includes('coarse')?{matches:false}:m.call(window,q)}), shot=n=>t.shot(phone,n);
 ok('page is drawn',await until(()=>phone.evaluate(()=>!page.hidden&&page.width>1000)));
 await sleep(300);await shot('1-watch');
 const wait=login('aaa','assets','http://localhost:18101/home'); await until(()=>phone.isVisible('#ask')); await phone.click('#go'); await until(()=>phone.evaluate(()=>go.textContent.includes('signed in'))); await phone.click('#go'); ok('a sign-in in the shared profile',(await wait).ok);
 // profiles: made by one agent, listed, used by another, apart from the shared one, all on the one page
 const none=await new Promise(r=>{const w=new WebSocket(`ws://127.0.0.1:17395/ws/browser/agent?as=zzz&profile=nope`);w.onopen=()=>r(false);w.onerror=()=>r(true)}); ok('an unknown profile is refused',none&&!fs.existsSync(t.H+'/.termulaa/browser/nope'));
 const made=await cli('create','work','the second portal account'); ok('makes a profile',made.c===0,made.o);
 const listed=await cli('profiles'); ok('lists them, with where the person signed in',/shared: .*\n  signed in to localhost \(\d/.test(listed.o)&&listed.o.includes('work: the second portal account'),listed.o);
 const inWork=(as,name)=>agent(as,name,'work');
 const w1=await inWork('aaa','assets'); const wp=await w1.contexts()[0].newPage(); await wp.goto('http://localhost:18101/home');
 ok('its sign-ins are apart',await wp.textContent('#who')==='signed out',await wp.textContent('#who')); ok('an agent\'s tabs are apart too',w1.contexts()[0].pages().length===1);
 await wp.evaluate(()=>{document.cookie='session=work'}); const w2=await inWork('ccc','other'); const wq=await w2.contexts()[0].newPage(); await wq.goto('http://localhost:18101/home');
 ok('another agent uses it, signed in',(await wq.textContent('#who')).includes('session=work'),await wq.textContent('#who')); await w2.close();
 await phone.click('#which'); ok('the page groups tabs by profile',await until(()=>phone.evaluate(()=>[...document.querySelectorAll('#tabs h2')].map(h=>h.textContent).sort().join()==='shared,work'))); await sleep(200); await shot('9-profiles');
 await phone.click('#which');
 await wp.goto('http://localhost:18101/login'); const box=await wp.locator('[name=user]').boundingBox();
 const wask=login('aaa','assets','http://localhost:18101/login','work','The second account.');
 ok('a request in it comes up, and says so',await until(()=>phone.evaluate(()=>!ask.hidden&&ask.textContent.includes('In the work profile.')))); await sleep(400); await shot('10-profile-ask');
 await phone.tap('#go'); await until(()=>phone.evaluate(()=>go.textContent.includes('signed in'))); 
 ok('and the form large',await until(()=>phone.evaluate(()=>!page.hidden&&new DOMMatrix(getComputedStyle(page).transform).a>.9),20000)); await sleep(300);
 await phone.touchscreen.tap(...await phone.evaluate(b=>{const m=new DOMMatrix(getComputedStyle(page).transform),r=view.getBoundingClientRect();return[r.left+m.e+(b.x+b.width/2)*m.a,r.top+m.f+(b.y+b.height/2)*m.a]},box));
 ok('a phone that does not call itself coarse gets its keyboard',await until(()=>phone.evaluate(()=>document.activeElement===typed))); await phone.click('#hide');
 await phone.click('#go'); ok('and is answered',(await wask).ok);
 const chromes=execFileSync('sh',['-c',`pgrep -f 'user-data-dir=${t.H}/.termulaa/browser/work/chrome.*remote-debugging-pipe' | head -1`]).toString().trim(); process.kill(+chromes,'SIGKILL');
 ok('one that dies takes only its own tabs from the page',await until(()=>phone.evaluate(()=>!which.hidden&&!which.textContent.includes('work profile')))); ok('the other goes on',await pa.evaluate(()=>1+1)===2);
 const w3=await inWork('aaa','assets'); ok('and starts again when asked for',(await w3.contexts()[0].newPage())!==null); for(const p of w3.contexts()[0].pages())await p.close(); await w3.close();
});
