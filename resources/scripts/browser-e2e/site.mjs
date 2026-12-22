// A site to sign in to (a.localhost) whose form is in a frame of another site (localtest via 127.0.0.1), with a list, a popup and a dialog.
import http from 'http';
const page=(b)=>`<!doctype html><meta name=viewport content="width=device-width"><style>body{font:16px system-ui;max-width:420px;margin:120px auto}input,select,button{display:block;width:100%;font:inherit;padding:10px;margin:8px 0;box-sizing:border-box}iframe{border:0;width:100%;height:300px}</style>${b}`;
http.createServer((q,r)=>{let d='';q.on('data',c=>d+=c).on('end',()=>{const u=new URL(q.url,'http://x');const h=q.headers.host;
 const html=(b,x={})=>{r.writeHead(200,{'content-type':'text/html',...x});r.end(page(b))};
 const form='<form method=post action=/in target=_top><h2>Sign in</h2><select name=country><option>India<option>Japan<option>Peru</select><input name=user type=email placeholder=Email autocomplete=username><input name=pass type=password placeholder=Password><button>Sign in</button></form>';
 if(u.pathname=='/login')html(form);
 else if(u.pathname=='/framed')html(`<h1>Portal</h1><iframe src="http://127.0.0.1:${process.argv[2]||18099}/login"></iframe>`);
 else if(u.pathname=='/in'){const p=new URLSearchParams(d);console.log('POST',d);r.writeHead(302,{location:'/home','set-cookie':[`session=${p.get('user')}`,`keep=${p.get('user')}; Max-Age=9999`]});r.end()}
 else if(u.pathname=='/home')html(`<h1 id=who style="height:90px;font-size:16px;overflow-wrap:anywhere">${q.headers.cookie||'signed out'}</h1><button onclick="window.open('/login')">popup</button><button id=ask onclick="document.title=confirm('Sure?')">confirm</button>`);
 else {r.writeHead(404);r.end()}})}).listen(+process.argv[2]||18099,'127.0.0.1');
