// An agent asks, the person signs in on a phone, the agent goes on; and what keeps them out of each other's way.
import { execFileSync } from 'child_process';
import { chromium, setup } from './common.mjs';

const t = await setup('main', 17393, 18099), { ok, sleep, until, agent, login, start } = t;
await t.run(async () => {
 const a=await agent('aaa','assets');
 const pa=await a.contexts()[0].newPage(); await pa.goto('http://localhost:18099/home');
 const c=await agent('ccc','other'); ok('agent B does not see A tab',c.contexts()[0].pages().length===0,c.contexts()[0].pages().length);
 const pc=await c.contexts()[0].newPage(); await pc.goto('http://localhost:18099/home'); ok('both work',await pc.textContent('#who')==='signed out');
 const [m1,m2x]=await Promise.all([Promise.all([1,2,3].map(()=>c.contexts()[0].newPage())),Promise.all([1,2].map(()=>a.contexts()[0].newPage()))]); await Promise.all([...m1,...m2x].map(p=>p.close())); ok('tabs opened at once',true);
 ok('A sees one tab',a.contexts()[0].pages().length===1);
 const phone=await t.phone(), shot=n=>t.shot(phone,n);
 ok('page is drawn',await until(()=>phone.evaluate(()=>!page.hidden&&page.width>1000),20000));
 await sleep(300);await shot('1-watch');
 // agent's request listener is on when the person types
 const heard=[]; pa.on('request',r=>heard.push(r.url()+' '+(r.postData()||'')));
 await pa.goto('http://localhost:18099/framed');
 const wait=login('aaa','assets','http://localhost:18099/framed');
 ok('ask shows',await until(()=>phone.isVisible('#ask')));await sleep(400);await shot('2-asked');
 await phone.click('#go'); await until(()=>phone.evaluate(()=>go.textContent.includes('signed in')));await sleep(400);await shot('3-taken');
 // where things are, from the site's own layout
 const tapPage=async(px,py)=>{const p=await phone.evaluate(([px,py])=>{const m=new DOMMatrix(getComputedStyle(page).transform),r=view.getBoundingClientRect();return[r.left+m.e+px*m.a,r.top+m.f+py*m.a]},[px,py]);await phone.touchscreen.tap(...p)};
 // frame is centred, 420 wide: form at x 430..850
 const agentEval=pa.title().then(()=>'late'); const early=await Promise.race([agentEval,sleep(700).then(()=>'held')]);
 ok('agent waits while held',early==='held',early);
 const sb=await chromium.launch(); const sp=await sb.newPage({viewport:{width:1280,height:800}}); await sp.goto('http://localhost:18099/framed'); const fr=sp.frames()[1];
 const mid=async s=>{const b=await fr.locator(s).boundingBox();return[b.x+b.width/2,b.y+b.height/2]};
 const [ux,uy]=await mid('[name=user]'),[px,py]=await mid('[name=pass]'),[bx,by]=await mid('button'); await sb.close();
 await tapPage(ux,uy); ok('keyboard opens on a field in another site\'s frame',await until(()=>phone.evaluate(()=>document.activeElement===typed)));
 await phone.keyboard.type('asha@example.con'); await phone.keyboard.press('Backspace'); await phone.keyboard.type('m'); await sleep(400);await shot('4-typing');
 const cut=[]; for(const width of [390,360,320]){await phone.setViewportSize({width,height:780});await sleep(80);if(!await phone.evaluate(()=>{const r=hide.getBoundingClientRect();return r.width>0&&r.left>=0&&r.right<=innerWidth}))cut.push(width)} await phone.setViewportSize({width:390,height:780}); ok('every key row shows Hide whole',!cut.length,cut.join());
 await phone.setViewportSize({width:390,height:460});await sleep(400);const open=await phone.evaluate(()=>browser.classList.contains('typing'));await phone.setViewportSize({width:390,height:780});
 ok('a keyboard closed by the phone brings the bar back',open&&await until(()=>phone.isVisible('#bar'),2000),open);
 await tapPage(ux,uy);await until(()=>phone.evaluate(()=>document.activeElement===typed));
 await phone.click('#keys button'); ok('next field is a password',await until(()=>phone.evaluate(()=>document.activeElement===secret)));
 await phone.keyboard.type('S3cret-pw!'); await phone.keyboard.press('Enter');
 ok('typed exactly',await until(()=>t.siteOut.includes('user=asha%40example.com&pass=S3cret-pw%21')),t.siteOut);
 await sleep(500);await shot('5-in');
 // the phone drops the page a while
 await phone.goto('about:blank');await sleep(500);
 const fresh=pa.evaluate(()=>location.href).then(v=>'ran '+v,e=>'threw '+e.message); const st=await Promise.race([fresh,sleep(700).then(()=>'held')]); ok('still held with the page gone',st==='held',st);
 await phone.goto(`http://127.0.0.1:17393/browser`); ok('comes back to it, held',await until(()=>phone.evaluate(()=>go.textContent.includes('signed in'))));
 await phone.click('#go'); const r=await wait; ok('agent is told',r.ok&&r.url.endsWith('/home'),JSON.stringify(r));
 ok('what waited goes on',(await fresh).startsWith('ran '),await fresh);
 await until(async()=>pa.url().endsWith('/home')); ok('agent is signed in',(await pa.textContent('#who')).includes('session=asha'),await pa.textContent('#who'));
 ok('agent never heard the password',!heard.join().includes('S3cret'),heard.join());
 // list, popup, dialog on the page itself
 await pa.goto('http://localhost:18099/login'); await pa.evaluate(()=>{const b=document.createElement('div');b.style='position:fixed;left:430px;top:125px;width:420px;height:50px';b.onclick=()=>(setTimeout(()=>document.querySelector('[name=user]').focus(),300),setTimeout(()=>document.querySelector('[name=user]').style.marginTop='30px',1100),setTimeout(()=>document.querySelector('[name=user]').style.marginTop='',2300));document.body.append(b)}); await until(()=>phone.evaluate(()=>which.textContent.includes('localhost')));
 await phone.click('#go');await until(()=>phone.evaluate(()=>go.textContent==='Give back'));await sleep(300);
 const sb2=await chromium.launch();const s2=await sb2.newPage({viewport:{width:1280,height:800}});await s2.goto('http://localhost:18099/login');
 const m2=async(p,s)=>{const b=await p.locator(s).boundingBox();return[b.x+b.width/2,b.y+b.height/2]};
 const sel=await m2(s2,'select');await s2.goto('http://localhost:18099/home');const pop=await m2(s2,'button:first-of-type'),conf=await m2(s2,'#ask');await sb2.close();
 await tapPage(640,150);ok('a field the page goes to a moment after the tap gets the keyboard',await until(()=>phone.evaluate(()=>document.activeElement===typed),2500));
 await phone.evaluate(()=>hide.click()); await tapPage(640,150); await until(()=>phone.evaluate(()=>document.activeElement===typed),2500); await phone.evaluate(()=>hide.click()); await sleep(2800);
 ok('put away, it stays away though the site moves the field',await phone.evaluate(()=>document.activeElement!==typed));
 await tapPage(...sel);ok('a list opens on the phone',await until(()=>phone.isVisible('#list')));await sleep(200);await shot('6-list');await phone.click('#list button:nth-child(2)');await sleep(200);
 await phone.click('#go');ok('and picks',await until(async()=>await pa.inputValue('select')==='Japan'));
 await pa.goto('http://localhost:18099/home');await phone.click('#go');await until(()=>phone.evaluate(()=>go.textContent==='Give back'));await sleep(300);
 await tapPage(...conf);ok('a dialog shows',await until(()=>phone.isVisible('#dialog')));await shot('7-dialog');await phone.click('#dialog .main');await sleep(200);
 await tapPage(...pop);ok('a popup is followed, held, and loads',await until(()=>phone.evaluate(()=>which.textContent.includes('/login')&&go.textContent==='Give back')));
 await sleep(400);await shot('8-popup'); await phone.click('#go'); ok('then it is the agent\'s',await until(()=>a.contexts()[0].pages().length===2));
 // sign-ins outlive a restart, session cookies too
 const [link]=await Promise.all([a.contexts()[0].waitForEvent('page',{timeout:4000}),pa.evaluate(()=>{const l=document.createElement('a');l.href='/login';l.target='_blank';l.rel='noopener';document.body.append(l);l.click()})]); await until(()=>link.url().endsWith('/login')); ok('a noopener link opens for its agent',link.url().endsWith('/login'),link.url());
 // macOS freezes apps when memory runs out, and wakes none that has no window
 const main=execFileSync('pgrep',['-f',`user-data-dir=${t.H}/.termulaa/browser/shared/chrome`]).toString().trim().split('\n').map(Number).find(p=>!execFileSync('ps',['-ww','-o','command=','-p',p]).toString().includes('--type='));
 process.kill(main,'SIGSTOP');
 ok('a frozen browser wakes for its agent',await Promise.race([pa.evaluate(()=>1).then(v=>v===1,()=>false),sleep(5000).then(()=>false)])); try{process.kill(main,'SIGCONT')}catch{}
 await a.close();await c.close(); t.stop(); await sleep(2500);
 ok('restarts',await start()); const d=await agent('ddd','third'); const pd=await d.contexts()[0].newPage(); await pd.goto('http://127.0.0.1:18099/home');
 const who=await pd.textContent('#who'); ok('stays signed in for the next agent',who.includes('keep=asha')&&who.includes('session=asha'),who);
 const told=await new Promise(r=>{const w=new WebSocket(`ws://127.0.0.1:17393/ws/browser/view?as=peek`);let last;w.onmessage=e=>{if(typeof e.data==='string'){const m=JSON.parse(e.data);if(m.t==='tabs')last=m.tabs}};setTimeout(()=>{w.close();r(last)},1500)}); ok('no tabs come back with it',told?.length===1&&told[0].agent==='third',JSON.stringify(told)); await d.close();
});
