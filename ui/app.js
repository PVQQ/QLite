function mount(host, request, language, readonly, gl = false) {
 const messages=__LABELS__;
 const lang=String(language||'en').toLowerCase().replace(/_/g,'-');
 const index=/^zh-(tw|hk|mo|hant)/.test(lang)?2:lang.startsWith('zh')?1:0;
 function t(key){
  const row=Object.prototype.hasOwnProperty.call(messages,key)?messages[key]:messages.service;
  return row[index]||row[0];
 }
 const root=host.attachShadow({mode:'open'});
 root.innerHTML=__PAGE__;
 const el=id=>root.getElementById(id);
 const all=(q,fn)=>root.querySelectorAll(q).forEach(fn);
 const show=(key,yes)=>el(key).hidden=!yes;
 const text=(key,value)=>el(key).textContent=value;
 const when=sec=>sec?new Date(sec*1000).toLocaleString():'—';
 all('[data-t]',n=>n.textContent=t(n.dataset.t));
 const attrs=['Name','Host','Port','UUID','SNI','Key','ShortID','Fingerprint','Spider'];
 const fingerprints=['chrome','firefox','safari'];
 const fields=['selected','mode','local','remote','direct','proxy','fallback','udp','dnsTCP','quic','ipv6','failover','boot','delay','fetch','nodesEvery','geoEvery','hour','geositeURL','geoipURL','lans','clients','failoverGroup','failoverFast'];
 let state={nodes:[],groups:[]},busy=false,dirtyGeo=false,editing='',timer,attempts=0,disposed=false;
 let tab='general',pending=false,sourceURL='',adding=false;
 // Only routers with more memory than the E750 list the nodes and test them.
 let testing=false,switchTarget='',refresher;
 const results=new Map();
 const on=()=>['running','starting','waiting'].includes(state.status);
 const groupID=()=>el('group').value;
 const currentGroup=()=>state.groups.find(g=>g.id===groupID());
 const groupOf=id=>state.nodes.find(n=>n.id===id)?.group;
 const groups=()=>{
  const rows=[...state.groups,{id:'manual',name:t('manual')}];
  if(state.nodes.some(n=>n.snapshot))rows.push({id:'snapshot',name:t('snapshot')});
  return rows;
 };
 // Bypass mode has lists of its own except on the E750.
 const hasLists=()=>el('mode').value==='custom'||!!state.full&&el('mode').value==='split';
 const getOpts=()=>Object.fromEntries(fields.map(k=>{
  const n=el(k);
  if(k==='local'&&el('mode').value==='global')return [k,state.options.local];
  if((k==='direct'||k==='proxy')&&!hasLists())return [k,state.options[k]];
  if(k==='delay'&&!el('boot').checked)return [k,state.options.delay];
  return [k,n.type==='checkbox'?n.checked:typeof state.options[k]==='number'?Number(n.value):n.value.trim()];
 }));
 const dirty=()=>{const opts=getOpts();return dirtyGeo||fields.some(k=>opts[k]!==state.options[k])};
 function notify(id,value='',kind=''){
  const n=el(id);
  text(id,value);show(id,!!value);
  n.className=(id==='ms'||id==='dnsMs'||id==='backupNote'?'result ':'')+kind;
 }
 const message=(value='',warn=false)=>notify('message',value,warn?'warn':'');
 // Keep the panel mounted while the selection and service status change.
 function nodePanel(){
  const panel=el('nodeNotice');
  panel.hidden=tab!=='nodes'&&(tab!=='general'||state.full)||!state.options;
  if(panel.hidden)return;
  const saved=state.options.selected;
  const draft=!state.full&&el('selected').value;
  const pending=draft&&draft!==saved;
  const standby=state.status==='running'&&state.standby;
  const id=switchTarget||(pending?draft:standby||saved);
  const node=state.nodes.find(n=>n.id===id);
  const phase=switchTarget?'switching':pending?'applyNode':!id?'none':
   standby?'inStandby':state.status==='running'?'active':
   on()?state.status:state.status==='off'?'chosenOnly':'savedNode';
  const group=groups().find(g=>g.id===node?.group);
  const label=node?(group?group.name+' / ':'')+node.name:id&&state.active||'—';
  if(panel.dataset.phase!==phase){
   panel.dataset.phase=phase;
   text('nodePhase',t(phase));
  }
  if(el('nodeTarget').textContent!==label){
   text('nodeTarget',label);
   el('nodeTarget').title=label;
  }
 }
 function lock(value){
  busy=value;
  const blocked=!!(busy||readonly||state.stateError||!state.options);
  all('button,input,textarea,select',n=>n.disabled=blocked);
  all('nav button',n=>n.disabled=busy);
  const empty=!el('selected').value;
  el('enabled').disabled=busy||readonly||(!on()&&(state.stateError||empty));
  el('dnsCheck').disabled=el('test').disabled=blocked||state.status!=='running';
  el('details').disabled=blocked||empty;
  el('view').disabled=el('use').disabled=blocked||!el('managed').value;
  el('apply').disabled=blocked||empty||!dirty();
  nodePanel();
  el('rename').disabled=blocked||!currentGroup()||el('groupName').value.trim()===currentGroup()?.name;
  el('refresh').disabled=blocked||!sourceURL;
  el('group').disabled=blocked||adding;
  show('test',state.status==='running');
  show('reset',state.customGeo);
  show('liteGeoHint',!state.full);
  show('delayRow',el('boot').checked);
  show('udpHint',!el('udp').checked);
  show('quicHint',el('quic').checked);
  text('quicHint',t(state.full?'quicHintFull':'quicHint'));
  const six=el('ipv6').value;
  if(six)text('ipv6Hint',t({auto:'ipv6AutoHint',block:'ipv6BlockHint',proxy:'ipv6ProxyHint',direct:'ipv6DirectHint'}[six]));
  show('dnsTCPRow',el('udp').checked);show('dnsTCPHint',el('udp').checked);
  show('custom',hasLists());show('listHint',state.full);show('fallbackRow',el('mode').value==='custom');
  // In bypass mode the lists are exceptions that few people need.
  show('exceptions',el('mode').value!=='custom');
  if(el('mode').value==='custom')el('custom').open=true;
  text('directLabel',t(state.full?'myDirect':'directDomains'));text('proxyLabel',t(state.full?'myProxy':'proxyDomains'));
  show('localRow',el('mode').value!=='global');
  for(const k of ['failoverHint','failoverFields'])show(k,state.full&&el('failover').checked);
  for(const k of ['geoHint','ownRules','autoRows','clientPanel'])show(k,state.full);
  el('addClient').disabled=blocked||el('clientRules').childElementCount>=64;
  show('backupPanel',!readonly);
  show('stopBeforeRestore',on());
  el('restoreBackup').disabled=blocked||on()||!el('backupFile').files.length;
  const timed=el('nodesEvery').value>0||el('geoEvery').value>0;
  show('hourRow',timed);show('autoHint',timed);
  if(testing)el('testAll').disabled=false;
  if(el('mode').value)text('hint',t(state.full&&el('mode').value==='custom'?'customHintFull':el('mode').value+'Hint'));
 }
 function closeEditor(){
  editing='';
  attrs.forEach(k=>el('n'+k).value='');
  show('editor',false);show('library',true);
 }
 function clearSource(){
  sourceURL='';el('source').value='';el('groupName').value='';
 }
 function switchTo(name){
  tab=name;message();clearSource();closeEditor();
  if(name!=='diagnostics')clearBackup();
  adding=false;
  all('nav button',n=>n.setAttribute('aria-pressed',String(n.dataset.tab===tab)));
  all('section',n=>n.hidden=n.id!==tab);
  show('actions',tab==='general'||tab==='network');
  lock(busy);
 }
 // The order of rows is the rule priority. Keep the wire format out of the editor.
 function editRules(){
  const rows=[...el('clientRules').children],lines=[];
  for(const row of rows){
   const address=row.querySelector('input').value.trim();
   if(address)lines.push(address+' '+row.querySelector('select').value);
  }
  el('clients').value=lines.join('\n');
  text('clientCount',lines.length||'');
  message();feedback();lock(false);
 }
 function clientRow(address='',action='direct'){
  const row=document.createElement('div'),input=document.createElement('input'),select=document.createElement('select');
  row.className='clientRule';
  input.value=address;input.placeholder='192.168.1.20';input.autocomplete='off';
  input.spellcheck=false;input.autocapitalize='none';input.maxLength=64;
  input.setAttribute('aria-label',t('clientAddress'));
  select.setAttribute('aria-label',t('clientAction'));
  for(const key of ['direct','global','default'])select.add(new Option(t(key==='default'?'followRouter':key),key));
  select.value=action;input.oninput=select.onchange=editRules;
  row.append(input,select);
  function tool(label,symbol,fn){
   const b=document.createElement('button');
   b.title=t(label);b.setAttribute('aria-label',b.title);b.textContent=symbol;
   b.onclick=()=>{fn();editRules()};row.append(b);
  }
  tool('moveUp','↑',()=>{if(row.previousElementSibling)row.previousElementSibling.before(row)});
  tool('moveDown','↓',()=>{if(row.nextElementSibling)row.nextElementSibling.after(row)});
  tool('delete','×',()=>row.remove());
  el('clientRules').append(row);
  return input;
 }
 el('addClient').onclick=()=>{const input=clientRow();editRules();input.focus()};
 function loadRules(){
  const rules=el('clients').value.trim();
  text('clientRules','');
  if(rules)for(const line of rules.split('\n'))if(line.trim())clientRow(...line.trim().split(/\s+/));
  text('clientCount',el('clientRules').childElementCount||'');
 }
 function failoverGroups(id){
  const select=el('failoverGroup');
  select.textContent='';select.add(new Option(t('allGroups'),''));
  for(const g of groups())if(g.id!=='snapshot')select.add(new Option(g.name,g.id));
  if(id&&![...select.options].some(n=>n.value===id))select.add(new Option(t('missingGroup'),id));
  select.value=id;
 }
 function option(n){
  const current=state.status==='running'&&state.options.selected===n.id;
  return new Option((current?t('current')+' · ':'')+n.name,n.id);
 }
 function populate(selected,group){
  const select=el('selected'),picker=el('group');
  select.textContent='';picker.textContent='';
  if(!state.nodes.length)select.add(new Option(t('select'),''));
  for(const g of groups()){
   const rows=state.nodes.filter(n=>n.group===g.id);
   picker.add(new Option(g.name,g.id));
   if(!rows.length)continue;
   const opt=document.createElement('optgroup');
   opt.label=g.name;
   for(const n of rows)opt.append(option(n));
   select.append(opt);
  }
  if(groupOf(selected))select.value=selected;
  else if(groupOf(state.options.selected))select.value=state.options.selected;
  if(groups().some(g=>g.id===group))picker.value=group;
  else if(groupOf(select.value))picker.value=groupOf(select.value);
 }
 function listNodes(preferred){
  const list=el('managed');
  const rows=state.nodes.filter(n=>n.group===groupID());
  list.textContent='';
  for(const n of rows)list.add(option(n));
  if(!rows.length)list.add(new Option(t('emptyGroup'),''));
  if(rows.some(n=>n.id===preferred))list.value=preferred;
  show('use',!!list.value);show('view',!!list.value);
 }
 function library(create=false){
  adding=create;
  clearSource();
  const g=currentGroup(),manual=!adding&&groupID()==='manual';
  const saved=!adding&&!!g;
  show('groupNodes',!adding);
  show('groupEditor',!readonly&&(adding||manual||saved));
  show('new',manual);show('cancelGroup',adding);
  show('addGroup',!adding);show('nameRow',!manual);
  for(const k of ['rename','deleteGroup','refresh'])show(k,saved);
  show('import',!saved);
  text('groupTitle',t(adding?'addGroup':manual?'importLink':'subscription'));
  text('sourceLabel',t(manual?'link':'source'));
  el('source').placeholder=manual?'vless://…':'https://…';
  el('source').maxLength=manual?24576:4096;
  el('groupName').placeholder=t('autoName');
  text('subSummary',saved?t('nodeCount')+' '+g.count+' · '+t('updated')+' '+when(g.updated):t('noSub'));
  show('subRow',saved||adding);show('quick',saved);
  if(state.full){show('list',!adding&&!!state.nodes.length);show('groupNodes',false);rows()}
  listNodes(el('selected').value);
  if(saved)el('groupName').value=g.name;
  lock(busy);
  if(adding)el('source').focus();
  return saved&&!readonly&&!state.stateError?g.id:'';
 }
 // How many links were left out, and why.
 function skips(reasons,always){
  const list=Object.entries(reasons||{}),total=list.reduce((sum,[,n])=>sum+n,0);
  const why=list.map(([k,n])=>t('skip_'+k)+(list.length>1?' '+n:''));
  return total||always?t('skipped')+' '+total+(total?' ('+why.join(', ')+')':''):'';
 }
 // A test goes through the node to a real page. An open port alone proves little.
 function verdict(id){
  const ms=results.get(id);
  return ms===undefined?t('try'):ms<0?'…':ms?ms+' ms':t('down');
 }
 function paintResult(id){
  const cell=root.querySelector('[data-try="'+CSS.escape(id)+'"]');
  if(!cell)return;
  cell.textContent=verdict(id);
  cell.classList.toggle('danger',results.get(id)===0);
 }
 function rows(){
  if(!state.full)return;
  const query=el('find').value.trim().toLowerCase(),box=el('rows');
  box.textContent='';
  for(const g of groups()){
   const nodes=state.nodes.filter(n=>n.group===g.id&&(!query||n.name.toLowerCase().includes(query)));
   if(!nodes.length)continue;
   const title=document.createElement('h3');
   title.textContent=g.name+' · '+nodes.length;box.append(title);
   if('updated' in g){
    // The saved address is used, so the form below need not be opened.
    const b=document.createElement('button');
    b.textContent=t('refresh');b.disabled=busy||readonly||state.stateError;
    b.onclick=()=>run('import',{group:g.id,source:'',name:''});title.append(b);
   }
   for(const n of nodes){
    const row=document.createElement('div'),name=document.createElement('span');
    row.className='node';name.textContent=n.name;row.append(name);
    if(n.protocol||n.slow){
     const kind=document.createElement('small');
     kind.textContent=[n.protocol,n.slow&&t('slowTag')].filter(Boolean).join(' · ');name.append(kind);
    }
    const button=(label,action,data)=>{
     const b=document.createElement('button');
     b.textContent=label;b.onclick=action;b.disabled=busy||readonly||state.stateError;
     if(data)b.dataset.try=data;
     row.append(b);return b;
    };
    const chosen=n.id===state.options.selected;
    button(verdict(n.id),()=>testOne(n.id),n.id);
    if(chosen||n.id===state.standby){
     const tag=document.createElement('em');
     tag.textContent=state.standby?t(n.id===state.standby?'inStandby':'chosen'):'✓';
     if(!state.standby)tag.setAttribute('aria-label',t('savedNode'));
     row.classList.add('on');
     // Keep the badge in the same space as Use, even on long node names.
     if(!state.standby){tag.className='nodeAction';row.append(tag)}
     else name.append(tag);
    }
    // A standby node may have left the list. It cannot be chosen then.
    if((!chosen||state.standby)&&!(n.snapshot&&n.id===state.standby)){
     const use=button(t('switch'),()=>run('use',{id:n.id}));
     if(!state.standby)use.className='nodeAction';
    }
    button(t('details'),()=>run('detail',{id:n.id}));
    box.append(row);paintResult(n.id);
   }
  }
  show('empty',!box.childElementCount&&!!query);
  text('testAll',t(testing?'stopTest':'testAll'));
 }
 // One at a time, however many are pressed. Each test takes a second Xray.
 let queue=Promise.resolve();
 function testOne(id){
  results.set(id,-1);paintResult(id);
  return queue=queue.then(()=>testNow(id));
 }
 async function testNow(id){
  if(disposed)return 'service';
  let ms=0,error='';
  try{const r=await call('try',{id});ms=r?.ms||0;error=r?r.error||'':'service'}catch(e){error='service'}
  // The core may refuse a single node. That is no reason to stop testing the others.
  const refused=error==='core';
  if(error&&!refused)results.delete(id);else results.set(id,ms);
  if(disposed)return error;
  paintResult(id);
  if(error)message(t(error),true);
  return refused?'':error;
 }
 async function testAll(){
  if(testing){testing=false;rows();return}
  message();
  testing=true;rows();
  for(const cell of [...root.querySelectorAll('[data-try]')]){
   if(!testing||disposed||await testOne(cell.dataset.try))break;
  }
  testing=false;
  if(!disposed)rows();
 }
 const call=async(action,extra={})=>{
  const payload=JSON.stringify({action,...extra});
  // GL validates the raw string. rpcd passes a JSON envelope to the controller.
  const bytes=new TextEncoder().encode(gl?payload:JSON.stringify({payload})).length;
  if(bytes>(gl?32000:65536))return {error:'requestLarge'};
  return request('action',{payload});
 };
 async function loadSource(id){
  if(!id)return;
  const result=await call('subscription',{group:id});
  if(disposed||tab!=='nodes'||adding||groupID()!==id)return;
  if(!result?.source){message(t('restoreURL'),true);return}
  sourceURL=result.source;el('source').value=sourceURL;
 }
 function openGroup(create=false){
  message();
  const id=library(create);
  if(id)run('subscription',{group:id});
 }
 all('nav button',n=>n.onclick=()=>{
  switchTo(n.dataset.tab);
  if(tab==='nodes'){
   const group=groupOf(el('selected').value);
   if(group)el('group').value=group;
   openGroup();
  }
  if(tab==='diagnostics'&&el('devicePanel').open)readDevice();
 });
 // Imported nodes may carry another fingerprint. Show it instead of a blank field.
 function fingerprintHint(){
  const fp=el('nFingerprint').value;
  const key=['android','360','random','randomized'].includes(fp)?'fpAuto':fingerprints.includes(fp)?'':'fpOld';
  if(key)text('fpHint',t(key));
  show('fpHint',!!key);
 }
 for(const k of attrs){
  const label=document.createElement('label'),span=document.createElement('span');
  label.className='row';span.textContent=t(k);
  const n=document.createElement(k==='Fingerprint'?'select':'input');
  n.id='n'+k;n.autocomplete='off';n.spellcheck=false;n.autocapitalize='none';
  if(k==='Port'){n.type='number';n.min='1';n.max='65535'}
  if(k==='Fingerprint'){for(const fp of fingerprints)n.add(new Option(fp,fp));n.onchange=fingerprintHint}
  label.append(span,n);el('attrs').append(label);
 }
 // Only VLESS with REALITY and Vision has a form. For the rest, the name can change.
 function editor(node,manual,info={}){
  switchTo('nodes');
  editing=node.ID||'';
  el('group').value=groupOf(editing)||'manual';
  text('origin',t(manual?'manual':'subscription'));
  show('library',false);show('editor',true);show('copyHint',!manual);
  show('delete',editing&&manual);
  text('saveNode',t(manual?'saveNode':'copyNode'));
  const form=info.classic!==false;
  text('protocol',info.protocol||'VLESS · REALITY · Vision');
  show('nameOnly',!form);show('slowHint',!!info.slow);
  const fp=node.Fingerprint||'chrome',list=el('nFingerprint');
  list.textContent='';
  for(const name of new Set([...fingerprints,fp]))list.add(new Option(name,name));
  for(const k of attrs){
   const n=el('n'+k);
   n.value=node[k]||'';n.readOnly=!form&&k!=='Name';
   n.parentElement.hidden=!form&&!['Name','Host','Port'].includes(k)&&!(k==='SNI'&&node.SNI);
  }
  list.value=fp;fingerprintHint();
  if(!form)show('fpHint',false);
 }
 function ipv6Status(value,mode){
  if(value==='block')return t(mode==='proxy'||mode==='auto'?'ipv6Limited':'blocked');
  return t({proxy:'taken',direct:'direct',tcp:'ipv6TCP',node:'ipv6Node',off:'ipv6Off',
            unprotected:'ipv6Unprotected',auto:'ipv6Auto'}[value]||'ipv6Pending');
 }
 function switchInfo(event){
  return event?.at?[when(event.at),t('reason_'+event.reason),t('result_'+event.result)].join(' · '):'';
 }
 function overview(){
  const o=state.options,running=state.status==='running';
  const g=groups().find(g=>g.id===groupOf(o.selected));
  const fallback=o.mode==='custom'?' · '+t('fallback')+' → '+t(o.fallback):'';
  const dns=[];
  if(o.mode==='split'||(o.mode==='custom'&&(o.direct.trim()||o.fallback==='direct')))dns.push(t('direct')+' '+o.local);
  const proxied=o.mode!=='custom'||o.proxy.trim()||o.fallback==='proxy'||o.clients.includes('global');
  if(proxied)dns.push(t('proxy')+' '+o.remote);
  text('status',t(state.status));el('status').dataset.state=state.status;
  show('statusInfo',!!o.selected);
  text('nodeLabel',t(running?'active':'savedNode'));
  const standby=state.nodes.find(n=>n.id===state.standby);
  text('active',(g?g.name+' / ':'')+state.active);
  if(standby){
   text('active',standby.name+' · '+t('inStandby'));
   text('standbyNote',t('standbyNote').replace('%s',state.active));
  }
  // The node in use may have left the subscription, also while nobody was looking.
  const gone=!standby&&running&&state.nodes.some(n=>n.snapshot&&n.id===o.selected);
  if(gone)text('standbyNote',t('gone'));
  show('standbyNote',!!standby||gone);
  const event=state.full&&switchInfo(state.lastSwitch);
  show('lastSwitch',!!event);
  if(event)text('lastSwitch',event);
  if(state.full){
   const pick=state.nodes.find(n=>n.id===el('selected').value);
   show('pickRow',false);show('failoverRow',true);
   show('nodeRow',!!pick);show('addLinks',!pick);
   text('nodeName',pick?pick.name:'');
  }
  text('routeStatus',t(o.mode)+fallback);
  text('dnsStatus',dns.join(' · '));
  const quic=o.quic&&(o.udp||!proxied)?'allowed':state.full&&o.mode==='split'?'proxyBlocked':'blocked';
  text('udpStatus',t(o.udp?'taken':'direct')+' / '+t(quic));
  // What the rules do can fall short of the setting. The firmware or the node decide.
  const six=running?state.ipv6:o.ipv6;
  text('ipv6Status',ipv6Status(six,o.ipv6));
  show('ipv6Warning',running&&six==='unprotected');
  el('enabled').checked=on();
 }
 function feedback(value='',kind=''){
  notify('feedback',value,kind);
  if(value&&!el('actions').hidden)el('feedback').scrollIntoView({block:'nearest'});
 }
 function paint(next,action){
  // Empty ubus arrays can round-trip through the GL Lua bridge as {}.
  for(const k of ['nodes','groups']){
   if(next[k]&&typeof next[k]==='object'&&!Object.keys(next[k]).length)next[k]=[];
  }
  if(!next.options||!Array.isArray(next.groups)||!Array.isArray(next.nodes))throw Error();
  const prior=state.status,previous=state.options;
  const draft=action==='refresh'&&previous?getOpts():null;
  next.options={lans:'',clients:'',failoverGroup:'',failoverFast:false,...next.options};
  if(next.status!=='starting'||next.options.selected!==switchTarget)switchTarget='';
  state=next;
  if(action==='init')dirtyGeo=!!next.geoPending;
  const sync=['init','apply','start'].includes(action);
  // Updating the rules saves their addresses, and nothing else.
  const saved=sync?fields.slice(1):['geo','resetGeo'].includes(action)?['geositeURL','geoipURL']:
   draft?fields.slice(1).filter(k=>draft[k]===previous[k]&&previous[k]!==next.options[k]):[];
  if(sync||action==='refresh'||action==='deleteGroup'||action==='import'||action==='renameGroup'){
   failoverGroups(saved.includes('failoverGroup')?next.options.failoverGroup:el('failoverGroup').value);
  }
  saved.forEach(k=>{
   const n=el(k);n[n.type==='checkbox'?'checked':'value']=next.options[k];
  });
  if(saved.includes('clients'))loadRules();
  if(action==='init'){
   el('custom').open=!!(next.options.direct||next.options.proxy);
   el('ownRules').open=!!(next.options.geositeURL||next.options.geoipURL);
  }
  if(action!=='poll'||prior!==next.status){
   const managed=el('managed').value;
   // On the full UI, focus only locates a new item in the library. Only
   // "Use" changes the saved node. The E750 has an editable draft picker.
   const follow=sync||draft&&draft.selected===previous.selected;
   const selected=next.full?next.options.selected:next.focus||(follow?next.options.selected:el('selected').value);
   populate(selected,next.group||el('group').value);
   if(action==='poll'||action==='refresh')listNodes(managed);
  }
  if(tab==='nodes'&&(action==='refresh'||(action==='poll'&&prior!==next.status))){
   rows();
   const g=currentGroup();
   if(g&&!adding)text('subSummary',t('nodeCount')+' '+g.count+' · '+t('updated')+' '+when(g.updated));
  }
  text('version','v'+next.version);text('coreVersion',next.core);
  overview();
  text('geoState',next.geo.from?t('ownFiles')+' · '+next.geo.from:'MetaCubeX · '+t((next.customGeo?'downloaded':'builtin')+(next.full?'Full':'')));
  if(next.full){
   for(const k of ['direct','proxy'])el(k).maxLength=16384;
   el('direct').placeholder='example.cn\ngeosite:apple-cn\ngeoip:cn';
   el('proxy').placeholder='example.org\ngeosite:netflix\ngeoip:telegram';
  }
  // The number of categories says more than a checksum.
  for(const [k,id,name] of [['sites','site','Geosite'],['ips','ip','GeoIP']]){
   const count=next.full&&next.geo[k];
   text(id+'Label',name+(count?'':' · SHA-256'));
   text(id+'Ver',(count?count+' '+t('categories')+' · ':'')+(next.geo[id]||'—'));
  }
  text('geoTimeLabel',t(next.customGeo?'updated':'installed'));
  text('geoTime',when(next.geo.updated));
  if(action==='import')message(t('added')+' '+next.added+' · '+skips(next.skipped,true)+' · '+t(next.moved?'moved':next.nodes.some(n=>n.snapshot)?'gone':next.full?'pickNode':'pending'));
  if(action==='renameGroup')message(t('renamed'));
  if(action==='deleteGroup')message(t('deleted'));
  if(action==='saveNode'){
   switchTo(next.full?'nodes':'general');feedback();message(t(next.full?'pickNode':'pending'));
   if(next.full&&next.focus)el('group').value=groupOf(next.focus)||'manual';
  }
  if(action==='deleteNode')closeEditor();
  if(['geo','resetGeo'].includes(action)){dirtyGeo=true;feedback();message(t('pendingGeo'))}
  if(['apply','start','stop'].includes(action)){
   notify('ms');notify('dnsMs');pending=false;
   if(action==='stop')feedback();
   else {
    dirtyGeo=false;
    pending=['starting','waiting'].includes(next.status);
    feedback(t(pending?'reloading':on()?'applied':'savedOnly'),pending?'pending':'');
   }
  }
  if(pending&&!['waiting','starting'].includes(next.status)){
   pending=false;
   feedback(t(next.status==='running'?'applied':next.status),next.status==='running'?'':'warn');
  }
  if(next.stateError)message(t('disk'),true);
  else if(!['waiting','starting','off','running'].includes(next.status))message(t(next.status),true);
 }
 function schedule(){
  clearTimeout(timer);
  if(!disposed&&['waiting','starting'].includes(state.status)&&attempts++<65)timer=setTimeout(()=>run('poll'),attempts<=3?2000:5000);
 }
 // Poll only the active status unless scheduled updates can change the lists.
 let refreshing=false;
 async function refresh(){
  const prior=state,o=prior.options;
  const stale=()=>disposed||!host.isConnected||busy||document.hidden||state!==prior;
  if(stale()||!o||refreshing||(['waiting','starting'].includes(prior.status)&&attempts<65))return;
  refreshing=true;
  try{
   if(!prior.full||!(o.nodesEvery||o.geoEvery)){
    const h=await call('health');
    if(stale())return;
    if(h?.status===prior.status&&h.ipv6===prior.ipv6&&h.selected===o.selected&&h.standby===prior.standby&&
       h.version===prior.version&&h.upgrade===prior.upgrade&&JSON.stringify(h.lastSwitch)===JSON.stringify(prior.lastSwitch))return;
   }
   const next=await request('state',{});
   if(stale()||!next?.options)return;
   if(upgrading(next.upgrade))return followUpgrade(next.upgrade);
   if(next.status===prior.status&&next.version===prior.version&&next.standby===prior.standby&&next.ipv6===prior.ipv6&&
     fields.every(k=>next.options[k]===o[k])&&JSON.stringify(next.lastSwitch)===JSON.stringify(prior.lastSwitch)&&
     next.stateError===prior.stateError&&next.geoPending===prior.geoPending&&
     JSON.stringify(next.geo)===JSON.stringify(prior.geo)&&JSON.stringify(next.groups)===JSON.stringify(prior.groups)&&
     JSON.stringify(next.nodes)===JSON.stringify(prior.nodes))return;
   attempts=0;paint(next,'refresh');lock(false);schedule();
  }catch(e){/* Leave the editor alone during a transient RPC failure. */}
  finally{refreshing=false}
 }
 refresher=setInterval(refresh,15000);
 document.addEventListener('visibilitychange',refresh);
 let checking=false;
 async function readDevice(){
  if(checking||disposed||busy||readonly||!el('devicePanel').open||tab!=='diagnostics')return;
  checking=true;el('readDevice').disabled=true;
  const box=el('deviceStats');
  text('deviceStats','');
  text('deviceTips',t('testing'));show('deviceTips',true);
  try{
   const info=await call('diagnostics');
   if(disposed)return;
   if(!info?.arch||info.error)throw Error();
   const size=n=>Number.isFinite(n)&&n>=0?(n/1024).toFixed(1)+' MiB':'—';
   function item(key,value){
    const row=document.createElement('div'),label=document.createElement('span'),detail=document.createElement('span');
    row.className='row';label.textContent=t(key);detail.textContent=value||'—';row.append(label,detail);box.append(row);
   }
   item('deviceModel',info.model);
   item('boardID',info.board);
   item('firmware',info.firmware);
   item('deviceArch',[info.target,info.arch].filter(Boolean).join(' · '));
   item('profile',info.full?'Full':'Lite');
   item('memory',size(info.ramKiB)+' / '+size(info.totalKiB));
   item('flashFree',size(info.freeKiB));
   item('tempFree',size(info.tmpKiB));
   item('firewallBackend',info.firewall==='nft'?'nftables':info.firewall==='iptables'?'iptables':t('unavailable'));
   item('udpSupport','TPROXY '+t(info.tproxy?'available':'unavailable')+' · ip-full '+t(info.ipFull?'available':'unavailable'));
   item('deviceLANs',info.lanNames);
   item('activeLAN',info.lan);
   item('deviceStatus',t(info.status));
   item('deviceIPv6',info.status==='running'?ipv6Status(info.ipv6,state.options.ipv6):'—');
   if(info.full)item('lastChange',switchInfo(info.lastSwitch));
   const tips=[];
   if(info.status==='running'&&info.ipv6==='unprotected')tips.push(t('ipv6Warning'));
   if(info.firewall==='none')tips.push(t('needFirewall'));
   if(!info.ipFull||!info.tproxy)tips.push(t('needTPROXY'));
   if(info.freeKiB>=0&&info.freeKiB<(info.full?49152:44800))tips.push(t('needStorage'));
   if((info.tmpKiB>=0&&info.tmpKiB<18432)||(info.ramKiB>=0&&info.ramKiB<(info.downloadKiB||32768)))tips.push(t('needRAM'));
   text('deviceTips',tips.join('\n'));show('deviceTips',!!tips.length);
  }catch(e){if(!disposed)text('deviceTips',t('service'))}
  finally{checking=false;el('readDevice').disabled=busy||readonly}
 }
 el('devicePanel').ontoggle=el('readDevice').onclick=readDevice;

 // Encrypt and decrypt on the browser. The router never receives the password.
 const cryptoReady=!!window.crypto?.subtle,chunk=18432,maxBytes=4*1024*1024,encrypted='qlite/1+aes-gcm';
 function clearBackup(){
  for(const key of ['backupPass','repeatPass','unlockPass','backupFile'])el(key).value='';
  show('unlockRow',false);notify('backupNote');
 }
 function chooseEncryption(){
  show('passFields',el('encrypt').checked);
  el('backupPass').value=el('repeatPass').value='';
 }
 el('encrypt').checked=cryptoReady;show('encryptRow',cryptoReady);
 show('cryptoHint',!cryptoReady);chooseEncryption();
 el('encrypt').onchange=chooseEncryption;
 el('backupPanel').ontoggle=()=>{if(!el('backupPanel').open)clearBackup()};
 el('backupFile').onchange=()=>{
  el('unlockPass').value='';
  show('unlockRow',!!el('backupFile').files.length&&cryptoReady);
  notify('backupNote');lock(busy);
 };
 const decode64=str=>Uint8Array.from(atob(str),c=>c.charCodeAt(0));
 function encode64(data){
  let out='';
  // Keep non-final chunks divisible by three so there is no padding in the middle.
  for(let i=0;i<data.length;i+=chunk)out+=btoa(String.fromCharCode(...data.subarray(i,i+chunk)));
  return out;
 }
 async function backupKey(pass,salt,usage){
  const key=await crypto.subtle.importKey('raw',new TextEncoder().encode(pass),'PBKDF2',false,['deriveKey']);
  return crypto.subtle.deriveKey({name:'PBKDF2',hash:'SHA-256',salt,iterations:600000},key,{name:'AES-GCM',length:256},false,[usage]);
 }
 async function seal(bytes,pass){
  const salt=crypto.getRandomValues(new Uint8Array(16)),iv=crypto.getRandomValues(new Uint8Array(12));
  const key=await backupKey(pass,salt,'encrypt');
  const cipher=await crypto.subtle.encrypt({name:'AES-GCM',iv},key,bytes);
  return JSON.stringify({format:encrypted,salt:encode64(salt),iv:encode64(iv),data:encode64(new Uint8Array(cipher))});
 }
 async function unseal(obj,pass){
  if(!cryptoReady)throw Error('cryptoHint');
  if(!pass)throw Error('needPass');
  const salt=decode64(obj.salt),iv=decode64(obj.iv),data=decode64(obj.data);
  if(salt.length!==16||iv.length!==12||data.length>maxBytes+16)throw Error();
  const key=await backupKey(pass,salt,'decrypt');
  try{return new Uint8Array(await crypto.subtle.decrypt({name:'AES-GCM',iv},key,data))}
  catch(e){throw Error('wrongPass')}
 }
 function readJSON(bytes){
  if(bytes.length>maxBytes)throw Error('backupSize');
  const obj=JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(bytes));
  if(obj?.format!=='qlite/1'||!obj.state)throw Error('backupInvalid');
 }
 async function backupRPC(action,params){
  if(disposed)throw Error();
  const reply=await call(action,params).catch(()=>null);
  if(!reply||disposed)throw Error('service');
  if(reply.error)throw Error(reply.error);
  return reply;
 }
 async function exportBackup(){
  const protect=el('encrypt').checked,pass=el('backupPass').value;
  if(protect&&(!cryptoReady||pass.length<10||pass!==el('repeatPass').value))throw Error('passMismatch');
  if(!protect&&!confirm(t('plainWarning')))return;
  let id='0',hash='',chunks=[];
  do{
   const reply=await backupRPC('backup',{id});
   if(!reply.hash||hash&&hash!==reply.hash||typeof reply.id!=='string'||!reply.source||
      reply.source.length>chunk||chunks.length>=Math.ceil(maxBytes/3*4/chunk))throw Error('backupChanged');
   hash=reply.hash;chunks.push(reply.source);id=reply.id;
  }while(id);
  const bytes=decode64(chunks.join(''));
  readJSON(bytes);
  const file=protect?await seal(bytes,pass):bytes;
  if(disposed)return;
  const a=document.createElement('a');
  a.href=URL.createObjectURL(new Blob([file],{type:'application/json'}));
  a.download='q-lite-'+(protect?'encrypted-':'backup-')+Date.now()+'.json';
  root.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(a.href),3000);
  el('backupPass').value=el('repeatPass').value='';
  notify('backupNote',t('exported'));
 }
 async function restoreBackup(){
  if(on())throw Error('backupRunning');
  const file=el('backupFile').files[0];
  if(!file||file.size>6*1024*1024)throw Error('backupSize');
  const obj=JSON.parse(await file.text());
  const bytes=obj?.format===encrypted?await unseal(obj,el('unlockPass').value):new Uint8Array(await file.arrayBuffer());
  readJSON(bytes);
  if(disposed||!confirm(t('confirmRestore')))return;
  const str=encode64(bytes);
  let id='';
  for(let i=0;i<str.length;i+=chunk){
   const more=i+chunk<str.length;
   const r=await backupRPC('restore',{source:str.slice(i,i+chunk),id,name:more?'more':'confirm'});
   if(more?!r.id:!r.restored)throw Error('backupInvalid');
   id=r.id;
  }
  clearBackup();
  results.clear();
  const next=await request('state',{}).catch(()=>null);
  if(disposed)return;
  if(next?.options){paint(next,'init');feedback();message()}
  notify('backupNote',t(next?.options?'restored':'restoreReload'));
 }
 async function transfer(fn){
  if(disposed||busy||readonly||testing)return;
  clearTimeout(timer);lock(true);
  notify('backupNote',t('transferring'),'pending');
  try{
   await fn();
   if(el('backupNote').classList.contains('pending'))notify('backupNote');
  }catch(e){
   const known=['backupRunning','backupInvalid','backupChanged','backupSize','passMismatch','wrongPass','needPass','cryptoHint','disk','service','busy'];
   if(!disposed)notify('backupNote',t(known.includes(e.message)?e.message:'backupInvalid'),'warn');
  }finally{if(!disposed){lock(false);schedule()}}
 }
 el('exportBackup').onclick=()=>transfer(exportBackup);
 el('restoreBackup').onclick=()=>transfer(restoreBackup);
 const upgrading=key=>key==='upgradeDownload'||key==='upgradeInstall';
 let upgradeTimer,missed=0;
 function followUpgrade(key){
  clearTimeout(timer);
  lock(true);
  notify('upgradeInfo',t(key),'pending');
  upgradeTimer=setTimeout(async()=>{
   if(disposed)return;
   try{
    const next=await request('state',{});
    if(disposed)return;
    if(!next?.upgrade||!next.options)throw Error();
    missed=0;
    if(upgrading(next.upgrade))return followUpgrade(next.upgrade);
    if(next.upgrade==='upgradeDone'){
     notify('upgradeInfo',t('upgradeDone'));
     text('version','v'+next.version);
     text('upgrade',t('upgradeReload'));
     el('upgrade').disabled=false;
     el('upgrade').onclick=()=>location.reload();
     return;
    }
    paint(next,'poll');
    notify('upgradeInfo',t(next.upgrade),'warn');
   }catch(e){
    if(disposed)return;
    if(++missed<15)return followUpgrade(key);
    notify('upgradeInfo',t('upgradeLost'),'warn');
   }
   lock(false);schedule();
  },2000);
 }
 el('upgrade').onclick=async()=>{
  if(busy||readonly||testing)return;
  clearTimeout(timer);
  lock(true);
  notify('upgradeInfo',t('upgradeChecking'),'pending');
  let submitted=false;
  try{
   const info=await call('checkUpgrade');
   if(disposed)return;
   if(info?.error||!info?.latest)throw Error();
   if(!info.available){notify('upgradeInfo',t('upgradeCurrent'));return}
   if(!confirm(t('upgradeConfirm').replace('%s',info.latest))){notify('upgradeInfo');return}
   submitted=true;
   const result=await call('upgrade',{id:info.latest});
   if(disposed)return;
   if(result?.error){submitted=false;notify('upgradeInfo',t(result.error),'warn');return}
   followUpgrade('upgradeDownload');
  }catch(e){
   if(disposed)return;
   if(submitted)followUpgrade('upgradeDownload');
   else notify('upgradeInfo',t('upgradeCheckFailed'),'warn');
  }finally{
   if(!submitted&&!disposed){lock(false);schedule()}
  }
 };
 async function run(action,extra={}){
  if(disposed||busy)return;
  clearTimeout(timer);
  if(action!=='poll'){attempts=0;message()}
  const result=action==='check'?'ms':action==='dnsCheck'?'dnsMs':'';
  const applying=action==='apply'||action==='start';
  const target=action==='use'?extra.id:action==='apply'?extra.options.selected:'';
  if(action==='use'||applying)switchTarget=target&&target!==state.options.selected?target:'';
  function failed(key,value){
   if(action==='use'||applying)switchTarget='';
   const msg=t(key)+(value?' '+value:'');
   if(result)notify(result,msg,'warn');
   else if(applying)feedback(msg,'warn');
   else message(msg,true);
  }
  if(result)notify(result,t('testing'),'pending');
  if(applying){pending=false;feedback(t('saving'),'pending')}
  lock(true);
  try{
   if(action==='subscription'){await loadSource(extra.group);return}
   const read=action==='init'||action==='poll';
   const next=await (read?request('state',{}):call(action,extra));
   if(disposed)return;
   if(!next)throw Error();
   if(next.error){failed(next.error==='geo'?'geoError':next.error==='udp'?'udpError':next.error,next.value||skips(next.skipped));return}
   if(action==='dnsCheck'){
    notify('dnsMs',t('dnsOK')+' · '+next.ms+' ms\nwww.google.com → '+next.address+' · '+t('answers')+' '+next.count);return
   }
   if(action==='check'){
    notify('ms',t('googleOK')+' · HTTP '+next.http+' · '+next.tls+'\n'+t('elapsed')+' '+next.ms+' ms · '+t('googleHelp'));return
   }
   if(action==='detail'){editor(next.node,next.manual,next);return}
   if(action==='report'){
    text('output',next.report);show('output',true);
    if(extra.download){
     const a=document.createElement('a');
     a.href=URL.createObjectURL(new Blob([next.report],{type:'text/plain;charset=utf-8'}));
     a.download='q-lite-'+Date.now()+'.txt';root.append(a);a.click();a.remove();
     setTimeout(()=>URL.revokeObjectURL(a.href),3000);
    }
    return
   }
   if(action==='stop')next.status='off';
   if(action==='start'||next.restarting){next.status='starting';next.standby=''}
   paint(next,action);
   if(tab==='nodes'&&action!=='poll')await loadSource(library());
  }catch(e){failed('service')}
  finally{
   el('enabled').checked=on();
   if(!disposed&&action==='init'&&upgrading(state.upgrade))followUpgrade(state.upgrade);
   else{lock(false);schedule()}
  }
 }
 for(const k of ['nodesEvery','geoEvery'])for(const [days,key] of [[0,'never'],[1,'daily'],[3,'threeDays'],[7,'weekly']])el(k).add(new Option(t(key),days));
 for(let h=0;h<24;h++)el('hour').add(new Option(String(h).padStart(2,'0')+':00',h));
 for(const k of fields)el(k).oninput=()=>{message();feedback();lock(false)};
 el('group').onchange=()=>openGroup();
 el('managed').onchange=()=>lock(false);
 el('use').onclick=()=>{el('selected').value=el('managed').value;switchTo('general');feedback()};
 el('goAdd').onclick=el('new').onclick=()=>editor({Port:443,Fingerprint:'chrome',Spider:'/'},true);
 el('goImport').onclick=()=>{switchTo('nodes');openGroup(true)};
 el('back').onclick=()=>{closeEditor();openGroup()};
 el('change').onclick=()=>root.querySelector('[data-tab=nodes]').click();
 el('find').placeholder=t('find');el('find').setAttribute('aria-label',t('find'));
 el('find').oninput=()=>rows();
 el('testAll').onclick=()=>testAll();
 el('listAdd').onclick=()=>el('new').onclick();
 el('details').onclick=()=>run('detail',{id:el('selected').value});
 el('view').onclick=()=>run('detail',{id:el('managed').value});
 el('saveNode').onclick=()=>{
  const node=Object.fromEntries(attrs.map(k=>[k,el('n'+k).value.trim()]));
  node.Port=Number(node.Port);
  run('saveNode',{id:editing,node});
 };
 el('delete').onclick=()=>{if(confirm(t('confirmDelete')))run('deleteNode',{id:editing})};
 el('addGroup').onclick=()=>openGroup(true);
 el('cancelGroup').onclick=()=>openGroup();
 el('groupName').oninput=()=>lock(false);
 el('rename').onclick=()=>run('renameGroup',{group:groupID(),name:el('groupName').value.trim()});
 el('deleteGroup').onclick=()=>{if(confirm(t('confirmGroup')))run('deleteGroup',{group:groupID()})};
 el('import').onclick=()=>{
  const source=el('source').value.trim();
  if(!source||(adding&&!source.startsWith('https://')))return message(t('url'),true);
  run('import',{source,group:adding?'':'manual',name:el('groupName').value.trim()});
 };
 el('refresh').onclick=()=>{
  const source=el('source').value.trim();
  if(!source.startsWith('https://'))return message(t('url'),true);
  if(source===sourceURL||confirm(t('replaceGroup')))run('import',{group:groupID(),source,name:el('groupName').value.trim()});
 };
 el('quick').onclick=()=>run('import',{group:groupID(),source:'',name:''});
 el('update').onclick=()=>run('geo',{options:getOpts()});
 el('reset').onclick=()=>run('resetGeo');
 el('test').onclick=()=>run('check');
 el('enabled').onchange=()=>el('enabled').checked?run('start',{options:getOpts()}):run('stop');
 el('apply').onclick=()=>run('apply',{options:getOpts()});
 el('dnsCheck').onclick=()=>run('dnsCheck');
 el('report').onclick=()=>run('report');
 el('download').onclick=()=>run('report',{download:true});
 switchTo('general');run('init');
 return ()=>{disposed=true;clearTimeout(upgradeTimer);clearTimeout(timer);clearInterval(refresher);document.removeEventListener('visibilitychange',refresh);clearSource();clearBackup()};
}
