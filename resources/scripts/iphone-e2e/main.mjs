import { createRequire } from 'module';
import { execFile } from 'child_process';
import { promisify } from 'util';
const { chromium } = createRequire(import.meta.url)('playwright');

const [, , T, S] = process.argv, run = promisify(execFile), pass = process.env.E2E_PASS;
const N=(...a)=>run(T+'/bin/termulaa',['notify',...a],{env:{HOME:T+'/home',PATH:'/usr/bin:/bin'}}).then(()=> 'ok',e=>'exit '+e.code+' '+e.stderr.trim());
const ua='Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.7 Mobile/15E148 Safari/604.1';
const b=await chromium.launch({channel:'chromium'}); let bad=0;
const ok=(n,v,x='')=>{ if(!v) bad++; console.log(v?'PASS':'FAIL',n,x); };
const wait=async(f,ms=8000)=>{const t=Date.now();while(Date.now()-t<ms){if(await f())return true;await new Promise(r=>setTimeout(r,150));}return false;};
async function phone(home, scheme='dark'){
  const c=await b.newContext({userAgent:ua,viewport:{width:390,height:844},deviceScaleFactor:2,hasTouch:true,isMobile:true,colorScheme:scheme});
  await c.grantPermissions(['notifications'],{origin:S});
  await c.addInitScript((home)=>{ Object.defineProperty(navigator,'standalone',{value:home});
    if(!home) return;
    const k='fake-sub', mk=(j)=>({toJSON:()=>JSON.parse(j),unsubscribe:async()=>{localStorage.removeItem(k);return true;}});
    const get=()=>{const j=localStorage.getItem(k);return j?mk(j):null;};
    PushManager.prototype.getSubscription=async()=>get();
    PushManager.prototype.subscribe=async(o)=>{ if(!o.userVisibleOnly||!o.applicationServerKey) throw 1;
      const kp=await crypto.subtle.generateKey({name:'ECDH',namedCurve:'P-256'},true,['deriveBits']);
      const j64=(u)=>btoa(String.fromCharCode(...new Uint8Array(u))).replace(/\+/g,'-').replace(/\//g,'_').replace(/=/g,'');
      localStorage.setItem(k,JSON.stringify({endpoint:'https://web.push.apple.com/fake-'+Math.random(),expirationTime:null,keys:{p256dh:j64(await crypto.subtle.exportKey('raw',kp.publicKey)),auth:j64(crypto.getRandomValues(new Uint8Array(16)))}})); return get(); };
  },home);
  const p=await c.newPage(); p.setDefaultTimeout(10000); const errs=[]; p.on('pageerror',e=>errs.push(String(e))); p.on('console',m=>{if(m.type()==='error')errs.push(m.text());});
  return {c,p,errs};
}
async function signIn(p,path='/'){ await p.goto(S+path); if(await p.locator('main a[href^="/auth/login"]').count()) await p.click('main a[href^="/auth/login"]');
  await p.fill('input[name=username]','admin'); await p.fill('input[name=password]',pass); await p.keyboard.press('Enter'); await p.waitForSelector('nav'); }
const shot=(p,n)=>p.screenshot({path:`${T}/${n}.png`});

async function safari(){ const {p,errs}=await phone(false); await signIn(p);
  await p.waitForSelector('#list .agent'); ok('Safari: the line says Show how', await p.locator('#iphone-line a:visible').innerText()==='Show how' && await p.locator('#iphone-line button.btn:visible').count()===0);
  await shot(p,'1-safari-agents'); await p.click('#iphone-line a'); await p.waitForSelector('.steps:visible'); await shot(p,'2-safari-settings');
  ok('Safari: no Turn on', await p.locator('#this-iphone button:visible').count()===0);
  ok('Safari: page fits', await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await p.goto(S+'/'); await p.waitForSelector('#iphone-line:visible'); await p.click('#iphone-line .x'); await p.reload(); await p.waitForSelector('#list .agent');
  ok('Safari: the cross hides it for good', !await p.locator('#iphone-line').isVisible()); ok('Safari: no page errors',!errs.length,errs.join('|')); }

async function app(){ const {c,p,errs}=await phone(true); await p.goto(S+'/#abc/d%20e');
  ok('signed out: the agent survives sign-in', (await p.locator('main a[href^="/auth/login"]').getAttribute('href')).endsWith(encodeURIComponent('/#abc/d%20e')));
  await signIn(p,'/#abc/d%20e'); ok('and it is there after', p.url()===S+'/#abc/d%20e', p.url());
  await p.goto(S+'/'); await p.reload(); await p.waitForSelector('#iphone-line button.btn:visible'); await shot(p,'3-app-agents');
  await p.click('#iphone-line button.btn'); ok('Turn on: the line goes', await wait(async()=>!await p.locator('#iphone-line').isVisible()));
  await p.goto(S+'/settings'); await p.waitForSelector('text=gets notifications'); await shot(p,'4-app-settings-on');
  ok('this iPhone is listed once', await p.locator('[data-iphone]:visible').count()===0 && await p.locator('[data-iphone]').count()>=1);
  const r=await N('decision','Two tests fail on the release branch. Fix them now, or ship without them?','-from','[shop] release','-key','a key/1','-body','Both are in checkout.','-reply','none');
  ok('a machine seals to it and hears that Apple is unreachable', /Apple could not be reached|502/.test(r), r);
  // deliver it as the browser would, once opened
  await p.goto(S+'/'); await p.waitForSelector('.needs .agent'); const cdp=await c.newCDPSession(p); let reg; cdp.on('ServiceWorker.workerRegistrationUpdated',e=>{for(const x of e.registrations) if(!x.isDeleted) reg=x.registrationId;}); await cdp.send('ServiceWorker.enable'); await wait(async()=>reg);
  const machine=(await p.evaluate(async()=>(await (await fetch('/api/machines')).json()).machines.find(m=>m.online).id)).slice(0,8);
  const push=(o)=>cdp.send('ServiceWorker.deliverPushMessage',{origin:S,registrationId:reg,data:JSON.stringify({machine,...o})});
  const shown=()=>p.evaluate(async()=>(await (await navigator.serviceWorker.getRegistration()).getNotifications()).map(n=>[n.title,n.body,n.data.page]));
  // About one simulated push in ten is lost here, though the page closes none and
  // the worker runs. Why is not known, so a second try is printed.
  const first=async()=>{ await push({title:'[shop] release',body:'first?',agent:'a key/1',asks:true}); return wait(async()=>(await shown()).length===1,3000); };
  let up=await first(); if(!up){ console.log('NOTE the first push did not show; sending it again'); up=await first(); } ok('shown',up,JSON.stringify(await shown()));
  await push({title:'[shop] release',body:'second?',agent:'a key/1',asks:true}); ok('a newer one replaces it',await wait(async()=>{const s=await shown();return s.length===1&&s[0][1]==='second?';}),JSON.stringify(await shown()));
  await push({title:'[shop] nightly',body:'done',agent:'nightly',asks:false}); await push({title:'gone',body:'answered?',agent:'nobody',asks:true});
  ok('an answered question is taken back, the rest stay',await wait(async()=>{const s=await shown();return s.length===2&&!s.some(x=>x[0]==='gone');},9000),JSON.stringify(await shown()));
  await new Promise(r=>setTimeout(r,4000)); ok('and still do after another refresh',(await shown()).length===2);
  const key=(await shown()).find(x=>x[1]==='second?')[2]; await p.goto(S+key); await p.waitForSelector('.said .msg'); ok('a tap lands on the agent', await p.locator('.who h1').innerText()==='[shop] release'); await shot(p,'5-app-agent');
  // removed elsewhere stays removed
  const id=await p.evaluate(()=>localStorage.getItem('iphone')); await p.evaluate(id=>fetch('/api/push/'+id,{method:'DELETE'}),id); await p.goto(S+'/settings');
  ok('removed on a computer: stays off',await wait(async()=>await p.locator('#this-iphone .dim').innerText()==='Notifications are off')); 
  await p.click('#this-iphone button'); ok('on again from Settings',await wait(async()=>await p.locator('#this-iphone .dim').innerText()==='gets notifications'));
  ok('no heading over nothing',!await p.locator('#paired').isVisible()); await p.route('**/api/push/*',r=>r.abort()); await p.click('form[action="/auth/logout"] button'); await p.waitForSelector('main a[href^="/auth/login"]'); ok('signing out forgets it, though the server did not hear',await p.evaluate(()=>!localStorage.getItem('iphone')&&!localStorage.getItem('fake-sub')));
  const real=errs.filter(e=>!/40[14]|ERR_FAILED/.test(e)); ok('app: no page errors',!real.length,real.join('|')); }

async function computer(){ const c=await b.newContext({viewport:{width:1200,height:800}}); const p=await c.newPage(); const errs=[]; p.on('pageerror',e=>errs.push(String(e))); await signIn(p); await p.goto(S+'/settings'); await shot(p,'6-computer-settings');
  ok('computer: unchanged, no iPhone parts',await p.locator('#this-iphone').count()===0&&await p.locator('#browser-notify').innerText()==='Turn on'&&!errs.length); }
async function odd(){ const {c,p}=await phone(true); await (await c.newCDPSession(p)).send('Emulation.setSafeAreaInsetsOverride',{insets:{top:59,bottom:34}});
  await signIn(p); const at=await p.evaluate(()=>[document.querySelector('.site').getBoundingClientRect().bottom,document.querySelector('.site .home').getBoundingClientRect().top,document.querySelector('main').getBoundingClientRect().top]);
  ok('the header is under the notch',at[0]===119&&at[1]>=59&&at[2]>=119,at.join());
  await c.addInitScript(()=>{ServiceWorkerContainer.prototype.register=async()=>{throw new Error('no worker');};}); await p.goto(S+'/settings');
  ok('without a service worker the card still speaks',await wait(async()=>await p.locator('#this-iphone .dim').innerText()==='Notifications are off'&&await p.locator('#this-iphone button').isVisible())); }

async function keyboard(){ const {c,p,errs}=await phone(false);
  await c.addInitScript(()=>{ const v=new EventTarget(); v.height=844; v.offsetTop=0; Object.defineProperty(window,'visualViewport',{value:v}); });
  await signIn(p); await p.click('.needs .agent a'); await p.waitForSelector('.said .msg'); await p.evaluate(()=>{document.querySelector('.reply').hidden=false;}); await p.focus('.reply textarea');
  for (const top of [0,180]) { await p.evaluate(top=>{visualViewport.height=470;visualViewport.offsetTop=top;visualViewport.dispatchEvent(new Event('resize'));},top);
    const at=await p.evaluate(()=>[document.querySelector('.reply').getBoundingClientRect().bottom,getComputedStyle(document.querySelector('.site nav')).display]); ok('the reply box is above the keyboard, at '+top,at[0]>top+400&&at[0]<=top+470&&at[1]==='none',at.join()); if(!top) await shot(p,'7-keyboard'); }
  ok('keyboard: no page errors',!errs.length,errs.join('|')); }

await N('decision','Two tests fail on the release branch. Fix them now, or ship without them?','-from','[shop] release','-key','a key/1','-body','Both are in checkout.','-reply','none');
await N('info','The nightly build passed.','-from','[shop] nightly','-key','nightly','-reply','none');
await Promise.all([safari(),app(),keyboard(),odd(),computer()].map(x=>x.catch(e=>{bad++;console.log('FAIL',e.message.split('\n').slice(0,4).join(' '));})));
await b.close(); console.log(bad?bad+' failed':'all passed'); process.exit(bad?1:0);
