package web

import (
	"io"
	"net/http"
	"strings"
)

// handleNodesPage serves the operator console for the multi-location layer:
// exit nodes, operator routes and per-client access overrides. It is a
// standalone page rather than a tab in the dashboard bundle, so it cannot
// break the SPA's routing and can be linked from it. The document contains no
// data; every row comes from /api/v3 with the session token the dashboard
// already stores.
func (ws *WebServer) handleNodesPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	admin := "/" + ws.adminPath()
	page := strings.NewReplacer(
		"__ADMIN__", admin,
		"__API__", admin+"/api/v3",
		"__DASH__", admin+"/dash/",
		"__LOGIN__", admin+"/login",
	).Replace(nodesPageHTML)
	_, _ = io.WriteString(w, page)
}

var nodesPageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Arta Infrastructure</title>
<style>
:root{color-scheme:dark;--bg:#070a10;--panel:#0d131c;--panel2:#111a26;--line:#223044;--text:#dbe6f2;--muted:#8ba2ba;--cyan:#22d3ee;--green:#45d483;--red:#f4777a;--amber:#f2c14e}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--text);font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif}
a{color:var(--cyan);text-decoration:none}.top{display:flex;align-items:center;justify-content:space-between;padding:14px 22px;border-bottom:1px solid var(--line);background:#0a0f17;position:sticky;top:0;z-index:5}
.brand{display:flex;align-items:center;gap:10px;font-weight:800;letter-spacing:.08em;font-size:13px}.brand i{width:9px;height:9px;border-radius:50%;background:var(--cyan);box-shadow:0 0 14px var(--cyan)}.brand small{color:var(--muted);font-weight:500;letter-spacing:.16em}
.top nav{display:flex;gap:14px;align-items:center;font-size:12px}.top button{background:transparent;border:1px solid var(--line);color:var(--muted);padding:6px 10px;border-radius:6px;cursor:pointer}.top button:hover{color:var(--text);border-color:#33506f}
main{max-width:1180px;margin:0 auto;padding:24px 18px 60px}.hero h1{font-size:22px;margin:0 0 4px}.hero p{color:var(--muted);margin:0 0 18px}
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:10px;margin-bottom:18px}.stat{background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:12px}.stat b{display:block;font-size:22px}.stat span{color:var(--muted);font-size:11px;text-transform:uppercase;letter-spacing:.08em}
.tabs{display:flex;gap:6px;border-bottom:1px solid var(--line);margin-bottom:16px;overflow:auto}.tabs button{background:none;border:0;border-bottom:2px solid transparent;color:var(--muted);padding:10px 14px;cursor:pointer;font-weight:600;white-space:nowrap}.tabs button.on{color:var(--cyan);border-bottom-color:var(--cyan)}
.card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:16px;margin-bottom:16px}.card h2{font-size:15px;margin:0 0 12px;display:flex;justify-content:space-between;align-items:center}.card h2 small{color:var(--muted);font-weight:400}
form.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(140px,1fr));gap:8px;align-items:end;margin-bottom:12px}label{display:block;font-size:11px;color:var(--muted);margin-bottom:3px;letter-spacing:.04em}input,select{width:100%;background:var(--panel2);border:1px solid var(--line);color:var(--text);padding:7px 8px;border-radius:6px}input:focus,select:focus{outline:1px solid #2d6a86}
button.primary{background:#0e7490;border:1px solid #0891b2;color:#e6fbff;padding:8px 12px;border-radius:6px;cursor:pointer;font-weight:600}button.primary:hover{background:#0891b2}button.ghost{background:transparent;border:1px solid var(--line);color:var(--muted);padding:6px 9px;border-radius:6px;cursor:pointer}button.ghost:hover{color:var(--text);border-color:#33506f}button.danger{color:var(--red);border-color:#5a2a2e}
table{width:100%;border-collapse:collapse}th,td{text-align:left;padding:8px 6px;border-bottom:1px solid #182231;font-size:12.5px;vertical-align:middle}th{color:var(--muted);font-weight:600;font-size:11px;text-transform:uppercase;letter-spacing:.05em}tr:hover td{background:#0b121b}
code,.mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px}.tag{display:inline-block;padding:1px 7px;border-radius:999px;font-size:10.5px;border:1px solid var(--line);color:var(--muted)}.tag.ok{color:var(--green);border-color:#1f5138}.tag.bad{color:var(--red);border-color:#5a2a2e}.tag.warn{color:var(--amber);border-color:#5a4a22}
.dotw{display:inline-block;width:7px;height:7px;border-radius:50%;margin-right:5px}.green{background:var(--green)}.red{background:var(--red)}.amber{background:var(--amber)}.gray{background:#5a6b7d}
.token{margin:10px 0;padding:12px;border:1px dashed #2b5270;border-radius:8px;background:#0a1622}.token pre{white-space:pre-wrap;word-break:break-all;background:#071019;padding:8px;border-radius:6px;margin:6px 0}.notice{color:var(--muted);font-size:12px}.toast{position:fixed;right:16px;bottom:16px;background:#0f2833;border:1px solid #1d5b6b;color:#d9fbff;padding:10px 14px;border-radius:8px;opacity:0;transform:translateY(8px);transition:.2s;pointer-events:none;z-index:20}.toast.on{opacity:1;transform:none}
.row-actions{display:flex;gap:4px;flex-wrap:wrap}.row-actions button{font-size:11px;padding:4px 7px}.muted{color:var(--muted)}.right{text-align:right}.hidden{display:none!important}
@media(max-width:640px){.top{padding:12px}.top nav a{display:none}table{display:block;overflow:auto;white-space:nowrap}}
</style></head><body>
<header class="top"><div class="brand"><i></i> ARTA <small>INFRASTRUCTURE</small></div>
<nav><a href="__DASH__">Dashboard</a><a href="__DASH__clients">Clients</a><button id="logout">Sign out</button></nav></header>
<main>
<div class="hero"><h1>Multi-location control</h1><p>Exit nodes, domain routes and per-client access. Changes apply without restarting DNS.</p></div>
<div class="stats" id="stats"></div>
<div class="tabs"><button data-tab="nodes" class="on">Nodes</button><button data-tab="routes">Routes</button><button data-tab="access">Client access</button><button data-tab="probe">403 check</button></div>

<section id="panel-nodes">
<div class="card"><h2>Exit nodes <small id="nodeCount"></small></h2>
<form id="node-form" class="grid">
<div><label>Name</label><input name="name" placeholder="frankfurt" required></div>
<div><label>Country</label><select name="country" required><option value="">—</option><option>DE</option><option>TR</option><option>NL</option><option>FI</option><option>FR</option><option>AT</option><option>SE</option><option>GB</option><option>US</option><option>CA</option><option>AE</option></select></div>
<div><label>Public IPv4</label><input name="ip" placeholder="203.0.113.10" required></div>
<div><label>Max relays</label><input name="max" type="number" min="0" value="200"></div>
<div style="display:flex;gap:6px"><button class="primary" type="submit" id="node-submit">Add node</button><button class="ghost hidden" type="button" id="node-cancel">Cancel</button></div>
</form>
<div id="node-result"></div>
<div style="overflow:auto"><table><thead><tr><th>Node</th><th>Country</th><th>IPv4</th><th>Health</th><th>Relays</th><th>Status</th><th></th></tr></thead><tbody id="node-rows"></tbody></table></div>
<p class="notice">After creating a node, copy the one-time enrollment command. The node stays unselectable until the agent sends its first heartbeat.</p></div>
</section>

<section id="panel-routes" class="hidden">
<div class="card"><h2>Domain routes <small id="routeCount"></small></h2>
<form id="route-form" class="grid">
<div><label>Name</label><input name="name" placeholder="Game DE" required></div>
<div><label>Pattern</label><input name="pattern" placeholder="game.example.com or *.example.com" required></div>
<div><label>Action</label><select name="action"><option value="proxy">PROXY</option><option value="direct">DIRECT</option><option value="block">BLOCK</option></select></div>
<div><label>Country</label><select name="country"><option value="">Auto</option><option>DE</option><option>TR</option><option>NL</option><option>FI</option><option>FR</option><option>AT</option><option>SE</option><option>GB</option><option>US</option><option>CA</option><option>AE</option></select></div>
<div><label>Mode</label><select name="mode"><option value="auto">Auto</option><option value="manual">Manual</option></select></div>
<div><label>Priority</label><input name="priority" type="number" value="0"></div>
<div><label>Enabled</label><select name="enabled"><option value="1">Yes</option><option value="0">No</option></select></div>
<div style="display:flex;gap:6px"><button class="primary" type="submit" id="route-submit">Add route</button><button class="ghost hidden" type="button" id="route-cancel">Cancel</button></div>
</form>
<div id="route-result"></div>
<div style="overflow:auto"><table><thead><tr><th>Pattern</th><th>Action</th><th>Country</th><th>Mode</th><th>Priority</th><th>On</th><th></th></tr></thead><tbody id="route-rows"></tbody></table></div>
<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:12px"><button class="ghost" id="route-export">Export JSON</button><label class="ghost" style="cursor:pointer;padding:6px 9px;border:1px solid var(--line);border-radius:6px">Import JSON<input id="route-import" type="file" accept="application/json" class="hidden"></label><span class="notice" id="import-result"></span></div></div>
</section>

<section id="panel-access" class="hidden">
<div class="card"><h2>Per-client exit <small id="clientCount"></small></h2>
<p class="notice">A row overrides the route for one subscriber. AUTO follows the domain route; MANUAL pins a country or node. New source IPs need to be bound in Clients first.</p>
<div style="overflow:auto"><table><thead><tr><th>Client</th><th>Source IP</th><th>Policies</th><th>Mode</th><th>Country</th><th></th></tr></thead><tbody id="client-rows"></tbody></table></div></div>
</section>

<section id="panel-probe" class="hidden">
<div class="card"><h2>403 check <small>from this server</small></h2>
<p class="notice">The relay is a transparent TLS byte pipe, so a browser's 403 is not visible here. This check requests the site from the central host, which is the same region a DIRECT client uses. A 403 that disappears through an exit is a candidate for a PROXY route.</p>
<form id="probe-form" class="grid"><div><label>Domain or URL</label><input name="domain" placeholder="bank.example.com" required></div><div><button class="primary" type="submit">Check</button></div></form>
<div id="probe-result"></div></div>
<div class="card"><h2>Recent queries <small id="recentCount"></small></h2>
<p class="notice">Distinct domains from the in-memory query ring (last 100 questions). Check one, then add it as a route if it returns 403.</p>
<div style="overflow:auto"><table><thead><tr><th>Domain</th><th>Action</th><th>Count</th><th></th></tr></thead><tbody id="recent-rows"></tbody></table></div></div>
</section>
</main><div class="toast" id="toast"></div>
<script>
var ADMIN='__ADMIN__',API='__API__',LOGIN='__LOGIN__';
var token=localStorage.getItem('hyperdns_token')||'';
if(!token){location.replace(LOGIN);}
var state={nodes:[],routes:[],clients:[],clientRoutes:[],recent:[],editNode:'',editRoute:''};
function esc(v){return String(v==null?'':v).replace(/[&<>"']/g,function(c){return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c];});}
function toast(msg,bad){var t=document.getElementById('toast');t.textContent=msg;t.className='toast on'+(bad?' bad':'');setTimeout(function(){t.className='toast';},3200);}
async function api(path,opts){opts=opts||{};opts.headers=Object.assign({'Content-Type':'application/json','Authorization':'Bearer '+token},opts.headers||{});var r=await fetch(API+path,opts);if(r.status===401){localStorage.removeItem('hyperdns_token');location.replace(LOGIN);throw new Error('unauthorized');}if(!r.ok){var t=await r.text();throw new Error(t||('HTTP '+r.status));}if(r.status===204)return null;return r.json();}
function copy(text){navigator.clipboard&&navigator.clipboard.writeText(text).then(function(){toast('Copied');},function(){toast('Copy failed',true);});}
function countryTag(c){return c?'<span class="tag">'+esc(c)+'</span>':'<span class="muted">auto</span>';}
function renderStats(){var healthy=state.nodes.filter(function(n){return n.health&&n.health.healthy;}).length;var relays=state.nodes.reduce(function(a,n){return a+((n.health&&n.health.active_relays)||0);},0);var cards=[['Nodes',state.nodes.length],['Healthy',healthy],['Active relays',relays],['Routes',state.routes.length],['Clients',state.clients.length]];document.getElementById('stats').innerHTML=cards.map(function(c){return '<div class="stat"><b>'+c[1]+'</b><span>'+c[0]+'</span></div>';}).join('');}
function renderNodes(){document.getElementById('nodeCount').textContent=state.nodes.length+' total';var rows=document.getElementById('node-rows');if(!state.nodes.length){rows.innerHTML='<tr><td colspan="7" class="muted">No exit nodes yet.</td></tr>';return;}rows.innerHTML=state.nodes.map(function(n){var h=n.health||{};var ok=h.healthy;var status=n.status||'?';return '<tr><td><strong>'+esc(n.name||n.id)+'</strong><div class="mono muted">'+esc(n.id)+'</div></td><td>'+countryTag(n.country)+'</td><td class="mono">'+esc(n.public_ipv4)+'</td><td><span class="dotw '+(ok?'green':'red')+'"></span>'+(ok?'healthy':'down')+'</td><td>'+((h.active_relays||0))+' / '+n.max_relays+'</td><td><span class="tag '+(status==='active'?'ok':(status==='draining'?'warn':''))+'\">'+esc(status)+'</span></td><td class="right"><div class="row-actions"><button class="ghost" data-act="edit-node" data-id="'+esc(n.id)+'">Edit</button><button class="ghost" data-act="node-status" data-id="'+esc(n.id)+'" data-status="active">Enable</button><button class="ghost" data-act="node-status" data-id="'+esc(n.id)+'" data-status="draining">Drain</button><button class="ghost danger" data-act="del-node" data-id="'+esc(n.id)+'">Delete</button></div></td></tr>';}).join('');}
function renderRoutes(){document.getElementById('routeCount').textContent=state.routes.length+' total';var rows=document.getElementById('route-rows');if(!state.routes.length){rows.innerHTML='<tr><td colspan="7" class="muted">No operator routes. Presets still apply.</td></tr>';return;}rows.innerHTML=state.routes.map(function(rec){var r=rec.route||rec;var id=r.id;var on=r.enabled;return '<tr><td class="mono">'+esc(r.pattern||('rule: '+rec.rule))+'<div class="muted">'+esc(r.name||'')+'</div></td><td><span class="tag">'+esc((r.action||'proxy').toUpperCase())+'</span></td><td>'+countryTag(r.country)+'</td><td>'+esc(r.mode||'auto')+'</td><td>'+esc(r.priority||0)+'</td><td>'+(on?'<span class="tag ok">on</span>':'<span class="tag">off</span>')+'</td><td class="right"><div class="row-actions"><button class="ghost" data-act="edit-route" data-id="'+esc(id)+'">Edit</button><button class="ghost" data-act="toggle-route" data-id="'+esc(id)+'">'+(on?'Disable':'Enable')+'</button><button class="ghost danger" data-act="del-route" data-id="'+esc(id)+'">Delete</button></div></td></tr>';}).join('');}
function renderClients(){document.getElementById('clientCount').textContent=state.clients.length+' total';var byId={};state.clientRoutes.forEach(function(r){byId[r.client_id]=r;});var rows=document.getElementById('client-rows');if(!state.clients.length){rows.innerHTML='<tr><td colspan="6" class="muted">No clients yet. Add one in Clients.</td></tr>';return;}rows.innerHTML=state.clients.map(function(c){var cr=byId[c.id]||{};var mode=cr.mode||'auto';var country=cr.country||'';var opts=['DE','TR','NL','FI','FR','AT','SE','GB','US','CA','AE'].map(function(x){return '<option value="'+x+'"'+(x===country?' selected':'')+'>'+x+'</option>';}).join('');var sel='<select data-mode="'+esc(c.id)+'"><option value="auto"'+(mode==='auto'?' selected':'')+'>Auto</option><option value="manual"'+(mode==='manual'?' selected':'')+'>Manual</option></select>';var cs='<select data-country="'+esc(c.id)+'"><option value="">Auto</option>'+opts+'</select>';return '<tr><td><strong>'+esc(c.name||c.id)+'</strong><div class="mono muted">'+esc(c.id)+'</div></td><td class="mono">'+esc((c.allowed_ips||[]).join(', ')||'-')+'</td><td>'+((c.custom_policies||[]).length)+'</td><td>'+sel+'</td><td>'+cs+'</td><td class="right"><div class="row-actions"><button class="ghost" data-act="save-client" data-id="'+esc(c.id)+'">Save</button><button class="ghost" data-act="clear-client" data-id="'+esc(c.id)+'">Clear</button></div></td></tr>';}).join('');}
function renderRecent(){document.getElementById('recentCount').textContent=state.recent.length+' domains';var rows=document.getElementById('recent-rows');if(!state.recent.length){rows.innerHTML='<tr><td colspan="4" class="muted">No queries yet.</td></tr>';return;}rows.innerHTML=state.recent.map(function(d){return '<tr><td class="mono">'+esc(d.domain)+'</td><td><span class="tag">'+esc(d.action||'?')+'</span></td><td>'+d.count+'</td><td class="right"><div class="row-actions"><button class="ghost" data-act="probe-domain" data-domain="'+esc(d.domain)+'">Check 403</button></div></td></tr>';}).join('');}
function renderAll(){renderStats();renderNodes();renderRoutes();renderClients();renderRecent();}
async function load(){var res=await Promise.allSettled([api('/nodes'),api('/routes'),api('/clients/routing'),api('/clients'),api('/recent')]);if(res[0].status==='fulfilled')state.nodes=res[0].value.nodes||[];if(res[1].status==='fulfilled')state.routes=res[1].value.routes||[];if(res[2].status==='fulfilled')state.clientRoutes=res[2].value.routes||[];if(res[3].status==='fulfilled')state.clients=res[3].value.clients||[];if(res[4].status==='fulfilled')state.recent=res[4].value.domains||[];renderAll();var bad=res.filter(function(x){return x.status==='rejected';});if(bad.length)toast('Some panels failed to load: '+bad[0].reason.message,true);}
document.querySelectorAll('.tabs button').forEach(function(b){b.onclick=function(){document.querySelectorAll('.tabs button').forEach(function(x){x.classList.toggle('on',x===b);});['nodes','routes','access','probe'].forEach(function(t){document.getElementById('panel-'+t).classList.toggle('hidden',t!==b.dataset.tab);});};});
document.getElementById('node-form').onsubmit=async function(e){e.preventDefault();var f=new FormData(e.target);var body={name:f.get('name'),country:f.get('country'),public_ipv4:f.get('ip'),max_relays:Number(f.get('max'))};try{if(state.editNode){await api('/nodes/'+encodeURIComponent(state.editNode),{method:'PATCH',body:JSON.stringify(body)});toast('Node updated');cancelNodeEdit();}else{var r=await api('/nodes',{method:'POST',body:JSON.stringify(body)});var cmd='sudo ./install-arta.sh exit --central '+location.origin+' --token '+r.enroll_token;document.getElementById('node-result').innerHTML='<div class="token"><strong>Node '+esc(r.node.id)+' created.</strong><p class="notice">Run this on the exit server. The token is shown once.</p><pre class="mono">'+esc(cmd)+'</pre><button class="ghost" data-act="copy" data-copy="'+esc(cmd)+'">Copy command</button></div>';toast('Node created');}e.target.reset();await load();}catch(err){toast(err.message,true);}};
document.getElementById('route-form').onsubmit=async function(e){e.preventDefault();var f=new FormData(e.target);var rec={route:{id:state.editRoute||('r-'+Date.now().toString(36)),name:f.get('name'),pattern:f.get('pattern'),action:f.get('action'),country:f.get('country'),mode:f.get('mode'),priority:Number(f.get('priority')),enabled:f.get('enabled')==='1',data_path:'direct_to_exit'}};try{if(state.editRoute){await api('/routes/'+encodeURIComponent(state.editRoute),{method:'PATCH',body:JSON.stringify(rec)});toast('Route updated');cancelRouteEdit();}else{await api('/routes',{method:'POST',body:JSON.stringify(rec)});toast('Route created');}e.target.reset();await load();}catch(err){toast(err.message,true);}};
document.getElementById('route-export').onclick=function(){var blob=new Blob([JSON.stringify(state.routes,null,2)],{type:'application/json'});var a=document.createElement('a');a.href=URL.createObjectURL(blob);a.download='arta-routes.json';a.click();URL.revokeObjectURL(a.href);};
document.getElementById('route-import').onchange=async function(e){var file=e.target.files[0];if(!file)return;try{var text=await file.text();var data=JSON.parse(text);var list=Array.isArray(data)?data:(data.routes||[]);var n=0;for(var i=0;i<list.length;i++){var rec=list[i];var body=rec.route?rec:{route:rec};if(!body.route.id)body.route.id='imp-'+Date.now().toString(36)+'-'+i;await api('/routes',{method:'POST',body:JSON.stringify(body)});n++;}document.getElementById('import-result').textContent=n+' routes imported';await load();}catch(err){document.getElementById('import-result').textContent='Import failed: '+err.message;}e.target.value='';};
document.addEventListener('click',async function(e){var b=e.target.closest('[data-act]');if(!b)return;var id=b.getAttribute('data-id');try{if(b.dataset.act==='node-status'){await api('/nodes/'+encodeURIComponent(id),{method:'PATCH',body:JSON.stringify({status:b.dataset.status})});toast('Node '+b.dataset.status);}else if(b.dataset.act==='del-node'){if(!confirm('Delete '+id+'?'))return;await api('/nodes/'+encodeURIComponent(id),{method:'DELETE'});toast('Node deleted');}else if(b.dataset.act==='edit-node'){var n=state.nodes.filter(function(x){return x.id===id;})[0];if(!n)return;var f=document.getElementById('node-form');f.elements['name'].value=n.name||'';f.elements['country'].value=n.country||'';f.elements['ip'].value=n.public_ipv4||'';f.elements['max'].value=n.max_relays||0;state.editNode=id;document.getElementById('node-submit').textContent='Save node';document.getElementById('node-cancel').classList.remove('hidden');window.scrollTo({top:0,behavior:'smooth'});return;}else if(b.dataset.act==='edit-route'){var rec=state.routes.filter(function(x){return (x.route&&x.route.id===id)||x.id===id;})[0];if(!rec)return;var r=rec.route||rec;var f=document.getElementById('route-form');f.elements['name'].value=r.name||'';f.elements['pattern'].value=r.pattern||'';f.elements['action'].value=r.action||'proxy';f.elements['country'].value=r.country||'';f.elements['mode'].value=r.mode||'auto';f.elements['priority'].value=r.priority||0;f.elements['enabled'].value=r.enabled?'1':'0';state.editRoute=id;document.getElementById('route-submit').textContent='Save route';document.getElementById('route-cancel').classList.remove('hidden');window.scrollTo({top:0,behavior:'smooth'});return;}else if(b.dataset.act==='toggle-route'){var rec2=state.routes.filter(function(x){return (x.route&&x.route.id===id)||x.id===id;})[0];var r2=rec2.route||rec2;var body={route:Object.assign({},r2,{enabled:!r2.enabled})};await api('/routes/'+encodeURIComponent(id),{method:'PATCH',body:JSON.stringify(body)});toast('Route updated');}else if(b.dataset.act==='del-route'){if(!confirm('Delete route '+id+'?'))return;await api('/routes/'+encodeURIComponent(id),{method:'DELETE'});toast('Route deleted');}else if(b.dataset.act==='save-client'){var mode=document.querySelector('[data-mode="'+CSS.escape(id)+'"]').value;var country=document.querySelector('[data-country="'+CSS.escape(id)+'"]').value;var body={mode:mode,country:mode==='manual'?country:''};if(mode==='manual'&&!country){toast('Choose a country for manual mode',true);return;}await api('/clients/'+encodeURIComponent(id)+'/routing',{method:'PUT',body:JSON.stringify(body)});toast('Client routing saved');}else if(b.dataset.act==='clear-client'){await api('/clients/'+encodeURIComponent(id)+'/routing',{method:'DELETE'});toast('Override cleared');}else if(b.dataset.act==='probe-domain'){checkDomain(b.dataset.domain);return;}else if(b.dataset.act==='probe-route'){var dom=b.dataset.domain;await api('/routes',{method:'POST',body:JSON.stringify({route:{id:'probe-'+Date.now().toString(36),name:'403 '+dom,pattern:dom,action:'proxy',mode:'auto',data_path:'direct_to_exit',enabled:true}})});toast('Route added for '+dom);await load();return;}else if(b.dataset.act==='copy'){copy(b.dataset.copy);return;}await load();}catch(err){toast(err.message,true);}});
async function checkDomain(domain){var box=document.getElementById('probe-result');box.innerHTML='<p class="notice">Checking '+esc(domain)+' from this server...</p>';try{var r=await api('/probe',{method:'POST',body:JSON.stringify({domain:domain})});var status=r.status||0;var cls=(status>=200&&status<400)?'ok':((status===403||status===451)?'bad':'warn');var html='<div class="token"><strong>'+esc(r.domain||domain)+'</strong> <span class="tag '+cls+'">'+(status||'ERROR')+'</span> <span class="muted">'+r.elapsed_ms+' ms</span>';if(r.location)html+='<div class="notice">→ '+esc(r.location)+'</div>';if(r.error)html+='<p class="notice">'+esc(r.error)+'</p>';if(status===403||status===451)html+='<p style="margin:8px 0 0"><button class="primary" data-act="probe-route" data-domain="'+esc(r.domain||domain)+'">Add '+esc(r.domain||domain)+' as PROXY route</button></p>';html+='</div>';box.innerHTML=html;}catch(e){box.innerHTML='<p class="notice">'+esc(e.message)+'</p>';}}
document.getElementById('probe-form').onsubmit=function(e){e.preventDefault();var f=new FormData(e.target);checkDomain(f.get('domain'));};
function cancelNodeEdit(){state.editNode='';document.getElementById('node-form').reset();document.getElementById('node-submit').textContent='Add node';document.getElementById('node-cancel').classList.add('hidden');}
function cancelRouteEdit(){state.editRoute='';document.getElementById('route-form').reset();document.getElementById('route-submit').textContent='Add route';document.getElementById('route-cancel').classList.add('hidden');}
document.getElementById('node-cancel').onclick=cancelNodeEdit;
document.getElementById('route-cancel').onclick=cancelRouteEdit;
document.getElementById('logout').onclick=function(){localStorage.removeItem('hyperdns_token');location.replace(LOGIN);};
load().catch(function(e){document.getElementById('stats').innerHTML='<div class="stat"><b>!</b><span>'+esc(e.message)+'</span></div>';});
</script></body></html>`
