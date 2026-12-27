'use strict';
const $ = id => document.getElementById(id);
const token = location.hash.slice(1) || sessionStorage.getItem('ldr-token'); if (token) sessionStorage.setItem('ldr-token', token); history.replaceState(null, '', location.pathname);
let data, selected = null, isNew = false, revision = '', original = '', unsupported = false;
const lines = el => $(el).value.split('\n').filter(x => x.trim() !== '');
const message = (text, error = false) => { $('notice').textContent = text; $('notice').className = text ? (error ? 'notice error' : 'notice success') : ''; };
async function api(path, options = {}) { const response = await fetch(path, {...options, headers: {'X-LDR-Token': token, ...(options.body ? {'Content-Type':'application/json'} : {})}}); const result = await response.json(); if (!response.ok) throw new Error(result.error || 'Request failed'); return result; }
function payload() { if (unsupported) throw Error('This profile contains values that cannot be preserved by this editor.'); const env = Object.create(null); for (const row of $('env').children) { const key = row.querySelector('.key').value.trim(); const value = row.querySelector('.value').value; if (!key) throw Error('Each environment variable needs a name.'); if (Object.hasOwn(env,key)) throw Error('Environment variable names must be unique.'); env[key] = value; } return {Version:1, Name:$('name').value.trim(), Extends:$('task').value, EnvFrom:lines('envFrom'), Env:env, PrependArgs:lines('prepend'), AppendArgs:lines('append')}; }
function snapshot() { try { return JSON.stringify(payload()); } catch { return 'invalid'; } }
function canLeave() { return $('editor').hidden || snapshot() === original || confirm('Discard your unsaved changes?'); }
function addEnv(key = '', value = '') { const row = document.createElement('div'); row.className = 'env-row'; const k = document.createElement('input'); k.className = 'key'; k.placeholder = 'NAME'; k.setAttribute('aria-label','Environment variable name'); k.value = key; const v = document.createElement('input'); v.className = 'value'; v.placeholder = 'Value'; v.setAttribute('aria-label','Environment variable value'); v.type = 'password'; v.autocomplete = 'off'; v.value = value; const show = document.createElement('button'); show.type='button'; show.className='text-button'; show.textContent='Show'; show.setAttribute('aria-label','Show or hide value'); show.onclick=()=>{v.type=v.type==='password'?'text':'password';show.textContent=v.type==='password'?'Show':'Hide';}; const remove=document.createElement('button');remove.type='button';remove.className='icon-button remove';remove.textContent='×';remove.setAttribute('aria-label','Remove variable');remove.onclick=()=>{row.remove();$('env-empty').hidden=$('env').children.length>0;}; row.append(k,v,show,remove);$('env').append(row);$('env-empty').hidden=true; }
function renderList() { $('profiles').replaceChildren(); if (!data.profiles.length) {const p=document.createElement('p');p.className='list-empty';p.textContent='No profiles yet';$('profiles').append(p);return;} for (const item of data.profiles) {const p=item.profile;const b=document.createElement('button');b.className='profile-item'+(selected===p.Name?' active':'');const icon=document.createElement('span');icon.className='profile-icon';icon.textContent='▷';const label=document.createElement('span');const title=document.createElement('strong');title.textContent=p.Name;const task=document.createElement('small');task.textContent=p.Extends;label.append(title,task);b.append(icon,label);b.onclick=()=>{if(canLeave()) edit(item)};$('profiles').append(b);} }
function edit(item) { isNew=!item; selected=item?.profile.Name || null; revision=item?.revision || ''; const p=item?.profile || {Name:'',Extends:'',EnvFrom:[],Env:{},PrependArgs:[],AppendArgs:[]}; unsupported = [p.EnvFrom, p.PrependArgs, p.AppendArgs].some(values => (values || []).some(value => value.trim() === '' || value.includes('\n') || value.includes('\r'))) || Object.values(p.Env || {}).some(value => value.includes('\n') || value.includes('\r')); $('unsupported').hidden = !unsupported; $('editor').querySelector('button[type=submit]').disabled = unsupported; $('empty').hidden=true;$('editor').hidden=false;$('name').value=p.Name;$('name').readOnly=!isNew;$('editor-title').textContent=isNew?'New profile':p.Name;$('badge').textContent=isNew?'NEW PROFILE':'SAVED PROFILE'; $('task').replaceChildren(new Option('Select a discovered task','')); for(const task of data.tasks || []) $('task').add(new Option(`${task.name} · ${task.id}`,task.id)); let found=(data.tasks||[]).some(t=>t.id===p.Extends); if(p.Extends&&!found) $('task').add(new Option(`${p.Extends} (unavailable)`,p.Extends)); $('task').value=p.Extends;$('broken').hidden=!p.Extends||found; $('envFrom').value=(p.EnvFrom||[]).join('\n');$('prepend').value=(p.PrependArgs||[]).join('\n');$('append').value=(p.AppendArgs||[]).join('\n');$('env').replaceChildren();for(const [k,v] of Object.entries(p.Env||{})) addEnv(k,v);$('env-empty').hidden=$('env').children.length>0;original=snapshot();message('');renderList(); }
function renderSuggestions() {
  const items = data.suggestions || []; $('suggestions-section').hidden = !items.length; $('suggestions').replaceChildren();
  for (const {task, label} of items) {
    const button = document.createElement('button'); button.type = 'button'; button.className = 'suggestion-card';
    const title = document.createElement('strong'); title.textContent = label;
    const detail = document.createElement('small'); detail.textContent = task.id;
    button.append(title, detail);
    button.onclick = () => {
      if (!canLeave()) return;
      edit(null);
      const stem = task.id.replace(/[^A-Za-z0-9._-]/g, '-') + '-local';
      const used = new Set([...data.profiles.map(item => item.profile.Name), ...(data.tasks || []).map(item => item.id)]);
      let name = stem; for (let n = 2; used.has(name); n++) name = `${stem}-${n}`;
      $('name').value = name; $('task').value = task.id; $('editor-title').textContent = label;
      original = snapshot(); $('editor').scrollIntoView({behavior: 'smooth', block: 'start'});
    };
    $('suggestions').append(button);
  }
}
async function load() {data=await api('/api/data');$('project').textContent=data.project; renderSuggestions(); if(data.profiles.length) { $('empty-title').textContent='Select a profile'; $('empty-description').textContent='Choose a profile from the sidebar to edit it, or create a new one.'; $('empty-new').textContent='Create a profile →'; } renderList();}
async function start(){try{if(!token)throw Error('Session token missing. Open the full URL shown by LDR.');await load();}catch(e){message(e.message,true);}}
$('new').onclick=$('new-top').onclick=$('empty-new').onclick=()=>{if(canLeave())edit(null)};
$('add-env').onclick=()=>addEnv();$('reset').onclick=()=>{if(confirm('Discard your unsaved changes?')) edit(isNew?null:data.profiles.find(x=>x.profile.Name===selected));};
$('task').onchange=()=>{$('broken').hidden=(data.tasks||[]).some(t=>t.id===$('task').value)||!$('task').value;};
$('editor').onsubmit=async e=>{e.preventDefault();try{const p=payload();const result=await api('/api/profile',{method:'POST',body:JSON.stringify({profile:p,revision,new:isNew})}); await load();edit(data.profiles.find(x=>x.profile.Name===p.Name));revision=result.revision;message('Profile saved. Run it with: ldr run '+p.Name);}catch(err){message(err.message,true);}};
window.addEventListener('beforeunload',e=>{if(!$('editor').hidden&&snapshot()!==original){e.preventDefault();e.returnValue='';}});start();
