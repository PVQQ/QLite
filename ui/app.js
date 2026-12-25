function mount(host, request, language, readonly) {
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
 const fields=['selected','mode','local','remote','direct','proxy','fallback','udp','dnsTCP','quic','ipv6','failover','boot','delay','fetch','nodesEvery','geoEvery','hour','geositeURL','geoipURL'];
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
  n.className=(id==='ms'||id==='dnsMs'?'result ':'')+kind;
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
  if(six)text('ipv6Hint',t({block:'ipv6BlockHint',proxy:'ipv6ProxyHint',direct:'ipv6DirectHint'}[six]));
  show('dnsTCPRow',el('udp').checked);show('dnsTCPHint',el('udp').checked);
  show('custom',hasLists());show('listHint',state.full);show('fallbackRow',el('mode').value==='custom');
  // In bypass mode the lists are exceptions that few people need.
  show('exceptions',el('mode').value!=='custom');
  if(el('mode').value==='custom')el('custom').open=true;
  text('directLabel',t(state.full?'myDirect':'directDomains'));text('proxyLabel',t(state.full?'myProxy':'proxyDomains'));
  show('localRow',el('mode').value!=='global');
  show('failoverHint',state.full&&el('failover').checked);
  for(const k of ['geoHint','ownRules','autoRows'])show(k,state.full);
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
  adding=false;
  all('nav button',n=>n.setAttribute('aria-pressed',String(n.dataset.tab===tab)));
  all('section',n=>n.hidden=n.id!==tab);
  show('actions',tab==='general'||tab==='network');
  lock(busy);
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
 const call=async(action,extra={})=>request('action',{payload:JSON.stringify({action,...extra})});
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
 function overview(){
  const o=state.options,running=state.status==='running';
  const g=groups().find(g=>g.id===groupOf(o.selected));
  const fallback=o.mode==='custom'?' · '+t('fallback')+' → '+t(o.fallback):'';
  const dns=[];
  if(o.mode==='split'||(o.mode==='custom'&&(o.direct.trim()||o.fallback==='direct')))dns.push(t('direct')+' '+o.local);
  const proxied=o.mode!=='custom'||o.proxy.trim()||o.fallback==='proxy';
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
  const six=running?state.ipv6||'off':o.ipv6;
  text('ipv6Status',t({proxy:'taken',direct:'direct',tcp:'ipv6TCP',node:'ipv6Node',off:'ipv6Off'}[six]||(o.ipv6==='proxy'?'ipv6Limited':'blocked')));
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
  const prior=state.status;
  if(next.status!=='starting'||next.options.selected!==switchTarget)switchTarget='';
  state=next;
  if(action==='init')dirtyGeo=!!next.geoPending;
  const sync=['init','apply','start'].includes(action);
  // Updating the rules saves their addresses, and nothing else.
  const saved=sync?fields.slice(1):['geo','resetGeo'].includes(action)?['geositeURL','geoipURL']:[];
  saved.forEach(k=>{
   const n=el(k);n[n.type==='checkbox'?'checked':'value']=next.options[k];
  });
  if(action==='init'){
   el('custom').open=!!(next.options.direct||next.options.proxy);
   el('ownRules').open=!!(next.options.geositeURL||next.options.geoipURL);
  }
  if(action!=='poll'||prior!==next.status){
   const managed=el('managed').value;
   // On the full UI, focus only locates a new item in the library. Only
   // "Use" changes the saved node. The E750 has an editable draft picker.
   const selected=next.full?next.options.selected:next.focus||(sync?next.options.selected:el('selected').value);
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
 // A background reload can fail even when both node IDs stay the same.
 async function refresh(){
  const prior=state,o=prior.options;
  if(disposed||busy||document.hidden||!prior.full||!(o?.failover||o?.nodesEvery||o?.geoEvery)||prior.status!=='running')return;
  const next=await request('state',{}).catch(()=>null);
  if(disposed||busy||state!==prior||!next?.options)return;
  if(next.status===prior.status&&next.options.selected===o.selected&&next.standby===prior.standby&&next.ipv6===prior.ipv6&&
     next.stateError===prior.stateError&&next.geoPending===prior.geoPending&&
     JSON.stringify(next.geo)===JSON.stringify(prior.geo)&&JSON.stringify(next.groups)===JSON.stringify(prior.groups)&&
     JSON.stringify(next.nodes)===JSON.stringify(prior.nodes))return;
  // Keep unsaved form fields. Follow "starting" through to success or failure.
  attempts=0;paint(next,'refresh');lock(false);schedule();
 }
 refresher=setInterval(refresh,15000);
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
 return ()=>{disposed=true;clearTimeout(upgradeTimer);clearTimeout(timer);clearInterval(refresher);clearSource()};
}
