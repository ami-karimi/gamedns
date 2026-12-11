package web

import (
	"fmt"
	"net/http"
)

// handleNodesPage serves the small operator page for the node registry. The
// document itself carries no data and no secrets; every row is fetched from
// /api/v3 with the session token the dashboard already stores, so a caller who
// only knows the admin path learns nothing. The full SPA is left untouched.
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
	_, _ = fmt.Fprintf(w, nodesPageHTML, admin, admin+"/login", admin+"/api/v3")
}

// The three %s slots are the admin path, the API base and the login URL. They
// are server-controlled hex/static strings, never request data.
const nodesPageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Arta Nodes</title>
<style>
body{font-family:system-ui,sans-serif;margin:2rem;background:#0b0e14;color:#d7e0ea}
h1{font-size:1.3rem}table{border-collapse:collapse;width:100%%;margin-top:1rem}
th,td{border-bottom:1px solid #24303f;padding:.5rem;text-align:left;font-size:.9rem}
th{color:#8fa6bd;font-weight:600}input,select,button{background:#131a24;color:#d7e0ea;border:1px solid #2b3a4d;padding:.4rem;border-radius:4px}
button{cursor:pointer}button:hover{border-color:#4f7fb0}.ok{color:#5fd18c}.bad{color:#f2777a}
form{display:flex;gap:.4rem;flex-wrap:wrap;margin:1rem 0}pre{background:#131a24;padding:1rem;overflow:auto;border-radius:4px}
</style></head><body>
<h1>Exit nodes</h1>
<p><a href="%s/dash/" style="color:#6fb3ff">← dashboard</a></p>
<form id="add">
<input name="name" placeholder="name" required><input name="country" placeholder="DE" size="3" required>
<input name="ip" placeholder="public IPv4" required><input name="max" type="number" value="100" min="0" style="width:6rem">
<button>Add node</button></form>
<pre id="out" hidden></pre>
<table><thead><tr><th>ID</th><th>Country</th><th>IPv4</th><th>Status</th><th>Health</th><th>Relays</th><th></th></tr></thead><tbody id="rows"></tbody></table>
<script>
const TOKEN_KEY='hyperdns_token';
const token=localStorage.getItem(TOKEN_KEY)||'';
const LOGIN='%s';
if(!token){location.replace(LOGIN);}
const API='%s';
async function api(path,opts){
  opts=opts||{};opts.headers=Object.assign({'Content-Type':'application/json','Authorization':'Bearer '+token},opts.headers||{});
  const r=await fetch(API+path,opts);
  if(r.status===401){localStorage.removeItem(TOKEN_KEY);location.replace(LOGIN);throw new Error('unauthorized');}
  if(!r.ok){throw new Error((await r.text())||r.status);}
  return r.status===204?null:r.json();
}
function cell(tr,text,cls){const td=document.createElement('td');td.textContent=text;if(cls)td.className=cls;tr.appendChild(td);return td;}
async function load(){
  const data=await api('/nodes');
  const rows=document.getElementById('rows');rows.textContent='';
  for(const n of data.nodes){
    const tr=document.createElement('tr');
    cell(tr,n.id);cell(tr,n.country);cell(tr,n.public_ipv4);cell(tr,n.status);
    cell(tr,n.health&&n.health.healthy?'healthy':'-',n.health&&n.health.healthy?'ok':'bad');
    cell(tr,String(n.health?n.health.active_relays:0));
    const actions=document.createElement('td');
    for(const [label,status] of [['drain','draining'],['disable','disabled'],['enable','active']]){
      const b=document.createElement('button');b.textContent=label;b.style.marginRight='.3rem';
      b.onclick=async()=>{await api('/nodes/'+encodeURIComponent(n.id),{method:'PATCH',body:JSON.stringify({status})});load();};
      actions.appendChild(b);
    }
    const del=document.createElement('button');del.textContent='delete';
    del.onclick=async()=>{if(!confirm('Delete '+n.id+'?'))return;await api('/nodes/'+encodeURIComponent(n.id),{method:'DELETE'});load();};
    actions.appendChild(del);tr.appendChild(actions);rows.appendChild(tr);
  }
}
document.getElementById('add').onsubmit=async e=>{
  e.preventDefault();const f=new FormData(e.target);
  try{
    const r=await api('/nodes',{method:'POST',body:JSON.stringify({
      name:f.get('name'),country:f.get('country'),public_ipv4:f.get('ip'),max_relays:Number(f.get('max'))})});
    const out=document.getElementById('out');out.hidden=false;
    out.textContent='Node '+r.node.id+' created.\nEnrollment token (shown once):\n'+r.enroll_token+
      '\n\nOn the exit host:\narta-exit -central '+location.origin+' -token '+r.enroll_token;
    e.target.reset();load();
  }catch(err){alert(err.message);}
};
load().catch(e=>{document.getElementById('rows').textContent=e.message;});
</script></body></html>`
