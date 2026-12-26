"""Use the actual packaged GL component in a browser, with a local mock RPC."""
import gzip
import os
import tarfile
from pathlib import Path
from playwright.sync_api import sync_playwright

with tarfile.open(Path('build/q-lite-mips.tgz')) as tar:
    luci=tar.extractfile('pkg/ui/www/luci-static/resources/view/q-lite.js').read().decode()
    source=gzip.decompress(tar.extractfile('pkg/ui/www/views/gl-sdk4-ui-q-lite.common.js.gz').read()).decode()

screens=os.getenv('QLITE_SCREENSHOTS')
only=os.getenv('QLITE_ONLY')
with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'),headless=True)
    for locale,caption in [] if only=='list' else [('zh-cn','应用'),('zh-tw','套用'),('en','Apply'),('de','Apply')]:
        page=browser.new_page(viewport={'width':375,'height':812},accept_downloads=True)
        page.set_default_timeout(4000)
        errors=[]
        page.on('pageerror',lambda e:errors.append(e))
        page.set_content('<meta charset="utf-8"><style>body{background:#ebecf1;margin:12px}</style><div id="app"></div>')
        page.evaluate("""() => {
            window.$getCookie = () => 'fixture';
            const interval=window.setInterval.bind(window);
            window.setInterval=(fn,delay,...args)=>{
                if(delay===15000){window.refreshState=fn;return 0}
                return interval(fn,delay,...args);
            };
            window.sample={active:'Node 01',version:'0.1.2',core:'26.12.22',status:'running',ipv6:'unprotected',nodes:[{id:'one',name:'Node 01',group:'sub1'},{id:'two',name:'Test <b>1</b>',group:'sub1'}],
             groups:[{id:'sub1',name:'example.org',updated:1781002800,count:2}],customGeo:false,geo:{ip:'0b2d80b71c59',site:'b8c5706889a8',updated:1781003100},
             options:{selected:'one',mode:'global',local:'223.5.5.5',remote:'1.1.1.1',direct:'',proxy:'',fallback:'proxy',udp:true,dnsTCP:false,quic:true,ipv6:'auto',failover:false,boot:true,delay:10,fetch:'auto',nodesEvery:0,geoEvery:0,hour:4,geositeURL:'',geoipURL:''}};
            window.$request=async (action,[cookie,obj,op,data])=>{
                if(cookie!=='fixture'||obj!=='q-lite'||action!=='call') throw Error();
                window.last=op==='action'?JSON.parse(data.payload):{};
                if(last.action==='geo'||last.action==='resetGeo'){
                    sample.customGeo=last.action==='geo';
                    return {...sample};
                }
                if(last.action==='report')return {report:'Q Lite 0.1.2\\nstatus=running'};
                if(last.action==='detail')return {node:{ID:last.id,Host:'node.example.org',Port:443,Name:'Node 01',Fingerprint:window.fp||'chrome'},manual:last.id==='local'};
                if(last.action==='subscription')return {source:last.group==='sub1'?'https://example.org/token':'https://example.org/second'};
                if(last.action==='dnsCheck')return {address:'192.0.2.7',count:2,ms:35};
                if(last.action==='check')return {tls:'TLS 1.3',http:204,ms:73};
                if(last.action==='renameGroup'){sample.groups.find(g=>g.id===last.group).name=last.name}
                if(last.action==='deleteGroup'){
                 sample.groups=sample.groups.filter(g=>g.id!==last.group);
                 sample.nodes=sample.nodes.filter(n=>n.group!==last.group);
                }
                if(last.action==='import'){
                 if(last.source.endsWith('bad'))return {error:'fetch'};
                 if(last.source.endsWith('slow'))return {error:'nodes',skipped:{slow:10,unsupported:1}};
                 if(!last.group){
                  sample.groups.push({id:'sub2',name:'example.org (2)',updated:1781002900,count:1});
                  sample.nodes.push({id:'three',name:'Node 01',group:'sub2'});
                 }
                 return {...sample,group:last.group||'sub2',skipped:{},added:1}
                }
                if(last.action==='saveNode'){sample.nodes.push({id:'local',name:last.node.Name,manual:true,group:'manual'});return {...sample,focus:'local'}}
                if(last.action==='deleteNode')sample.nodes=sample.nodes.filter(n=>n.id!==last.id);
                if(last.action==='apply'){
                    if(last.options.remote==='bad')return {error:'settings'};
                    sample.options=last.options;
                    if(window.restarting){window.restarting=false;return {...sample,restarting:true}}
                }
                if(last.action==='stop')sample.status='off';
                if(last.action==='start')sample.status='running';
                return JSON.parse(JSON.stringify(sample));
            }
        }""")
        page.evaluate("""(locale)=>{ const view="""+source+""";view.mounted.call({$el:document.querySelector('#app'),$i18n:{locale}}) }""",locale)
        q=lambda name:page.locator('.qlite #'+name)
        def tab(name):
            page.locator('[data-tab="'+name+'"]').click()
        def check(label):
            assert not errors,errors
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),label
            if screens and locale in ('en','zh-cn'):
                page.screenshot(path=f'{screens}/{locale}-{label}.png',full_page=True)
        assert q('apply').text_content()==caption and q('apply').is_disabled()
        assert q('version').text_content()=='v0.1.2'
        assert not q('clientPanel').is_visible() and not q('failoverFields').is_visible()
        assert q('selected').locator('option').nth(1).text_content()=='Test <b>1</b>'
        assert not q('selected').locator('b').count()
        assert q('selected').locator('option').nth(0).text_content()!='Node 01'
        # The MIPS build keeps its lists and has no node tests.
        assert q('selected').is_visible() and not any(q(name).is_visible() for name in ['nodeRow','failoverRow','list','standbyNote','listHint','autoRows','ownRules','geoHint'])
        assert 'Lite' in q('geoState').text_content()
        assert '1.1.1.1' in q('dnsStatus').text_content() and '223.5' not in q('dnsStatus').text_content()
        assert q('enabled').bounding_box()['y']<q('mode').bounding_box()['y']<q('selected').bounding_box()['y']
        assert 'GEO' in page.locator('[data-tab=network]').text_content()
        assert q('ipv6').input_value()=='auto'
        warning={'zh-cn':'关闭局域网 IPv6','zh-tw':'關閉區域網路 IPv6'}.get(locale,'Disable LAN IPv6')
        assert q('ipv6Warning').is_visible() and warning in q('ipv6Warning').text_content()
        assert q('ipv6Warning').get_attribute('role')=='alert' and q('enabled').is_checked()
        check('unprotected')
        for state in ('off','unprotected','block','node','proxy'):
            page.evaluate("async state=>{sample.ipv6=state;await refreshState()}",state)
            assert q('ipv6Warning').is_visible()==(state=='unprotected')
            assert q('ipv6').input_value()=='auto' and q('enabled').is_checked()
        check('mobile')
        q('test').click()
        assert all(s in q('ms').text_content() for s in ['HTTP 204','TLS 1.3','73 ms'])
        tab('diagnostics')
        q('dnsCheck').click()
        assert all(s in q('dnsMs').text_content() for s in ['192.0.2.7','35 ms','www.google.com'])
        check('dns')
        tab('network')
        assert q('liteGeoHint').is_visible() and not q('autoRows').is_visible()
        assert 'GEO' in q('update').text_content() and q('update').is_enabled()
        q('update').click()
        assert page.evaluate("last.action==='geo' && !last.options.geoipURL && !last.options.geositeURL")
        assert q('reset').is_visible() and q('apply').is_enabled()
        q('reset').click()
        assert page.evaluate("last.action==='resetGeo'") and not q('reset').is_visible()
        q('apply').click()
        tab('general')
        page.set_viewport_size({'width':930,'height':640})
        check('general')
        q('boot').uncheck()
        q('apply').click()
        assert q('feedback').is_visible() and q('feedback').text_content()
        q('boot').check()
        q('apply').click()
        q('enabled').uncheck()
        assert page.evaluate('last.action')=='stop' and q('boot').is_checked()
        q('mode').select_option('split')
        assert not q('direct').is_visible()
        tab('network')
        q('local').fill('')
        tab('general')
        q('mode').select_option('global')
        assert q('apply').is_disabled()
        tab('network')
        q('quic').uncheck()
        q('apply').click()
        assert q('feedback').is_visible()
        q('remote').fill('bad')
        q('apply').click()
        assert q('feedback').get_attribute('class')=='warn'
        q('remote').fill('1.1.1.1')
        assert not q('feedback').is_visible()
        assert page.evaluate('last.options.local')=='223.5.5.5'
        tab('general')
        q('mode').select_option('custom')
        q('direct').fill('example.com')
        tab('network')
        q('udp').uncheck()
        assert not q('dnsTCP').is_visible()
        q('udp').check()
        q('dnsTCP').check()
        q('quic').check()
        assert q('quicHint').is_visible()
        q('quic').uncheck()
        assert not q('quicHint').is_visible()
        hints={q('ipv6Hint').text_content()}
        for value in ('block','direct','proxy'):
            q('ipv6').select_option(value)
            hints.add(q('ipv6Hint').text_content())
        assert len(hints)==4 and all(hints)
        assert 'IPv4' in q('ipv6Hint').text_content() and 'IPv6' in q('ipv6Hint').text_content()
        assert q('ipVer').text_content()=='0b2d80b71c59'
        check('network')
        q('apply').click()
        assert page.evaluate('last.options.direct')=='example.com' and page.evaluate('last.options.ipv6')=='proxy'
        assert page.evaluate('last.options.mode')=='custom' and not page.evaluate('last.options.quic') and page.evaluate('last.options.dnsTCP')
        tab('general')
        assert not q('enabled').is_checked()
        q('details').click()
        assert q('nHost').input_value()=='node.example.org' and q('copyHint').is_visible()
        names=q('nFingerprint').locator('option').all_text_contents
        assert names()==['chrome','firefox','safari'] and not q('fpHint').is_visible()
        for fp in ['ios','randomized']:
            q('back').click()
            tab('general')
            page.evaluate('fp=>{window.fp=fp}',fp)
            q('details').click()
            assert q('nFingerprint').input_value()==fp and len(names())==4 and 'chrome' in q('fpHint').text_content()
        check('fingerprint')
        q('nFingerprint').select_option('chrome')
        assert not q('fpHint').is_visible()
        q('back').click()
        assert q('source').get_attribute('type')=='text'
        assert not q('showURL').count() and not q('hideURL').count()
        assert q('source').input_value()=='https://example.org/token'
        check('nodes')
        q('addGroup').click()
        assert not q('source').input_value()
        q('source').fill('https://example.org/second')
        q('import').click()
        assert q('group').input_value()=='sub2'
        assert q('groupName').input_value()=='example.org (2)'
        assert q('group').locator('option').all_text_contents()[:2]==['example.org','example.org (2)']
        assert q('source').input_value()=='https://example.org/second'
        assert q('selected').input_value()=='one'
        q('groupName').fill('Friends')
        q('rename').click()
        assert q('groupName').input_value()=='Friends'
        q('refresh').click()
        assert q('managed').input_value()=='three'
        q('source').fill('https://example.org/bad')
        page.once('dialog',lambda dialog:dialog.accept())
        q('refresh').click()
        assert q('message').get_attribute('class')=='warn' and q('managed').input_value()=='three'
        # It says why nothing could be imported.
        q('source').fill('https://example.org/slow')
        page.once('dialog',lambda dialog:dialog.accept())
        q('refresh').click()
        told=q('message').text_content()
        assert ' 11 (' in told and ' 10, ' in told and ' 1)' in told and 'skip_' not in told,told
        q('group').select_option('sub1')
        assert q('source').input_value()=='https://example.org/token'
        q('group').select_option('sub2')
        page.once('dialog',lambda dialog:dialog.accept())
        q('deleteGroup').click()
        assert q('group').input_value()=='sub1'
        q('group').select_option('manual')
        assert q('new').is_visible() and not q('deleteGroup').is_visible()
        assert not q('source').input_value()
        q('new').click()
        assert not q('nHost').input_value() and q('nPort').input_value()=='443'
        check('manual')
        q('nName').fill('Local 01')
        q('saveNode').click()
        assert q('selected').input_value()=='local' and q('apply').is_enabled()
        q('details').click()
        page.once('dialog',lambda dialog:dialog.accept())
        q('delete').click()
        assert not q('selected').locator('option[value=local]').count()
        assert not q('managed').input_value()
        tab('general')
        assert q('selected').input_value()=='one' and q('apply').is_disabled()
        q('enabled').check()
        assert page.evaluate('last.action')=='start'
        assert q('nodeNotice').get_attribute('data-phase')=='starting'
        if locale=='en':
            page.evaluate("sample.status='waiting'")
            page.locator("#nodeNotice[data-phase='waiting']").wait_for(state='visible',timeout=6000)
            page.evaluate("sample.status='running'")
        q('test').wait_for(state='visible',timeout=6000)
        assert q('feedback').is_visible() and q('feedback').get_attribute('class')==''
        if locale=='en':
            for field,value,phase in [('quic',True,'starting'),('selected','two','switching'),('selected','one','switching')]:
                page.evaluate('window.restarting=true')
                if field=='quic':
                    tab('network')
                    q(field).set_checked(value)
                    tab('general')
                else:q(field).select_option(value)
                q('apply').click()
                assert q('nodeNotice').get_attribute('data-phase')==phase
                q('test').wait_for(state='visible',timeout=6000)
                assert q('nodeNotice').get_attribute('data-phase')=='active'
        page.evaluate('window.restarting=true')
        q('mode').select_option('global')
        q('apply').click()
        assert q('feedback').get_attribute('class')=='pending'
        q('test').wait_for(state='visible',timeout=6000)
        assert q('feedback').get_attribute('class')==''
        assert q('selected').locator('option').nth(0).text_content()!='Node 01'
        page.evaluate('window.restarting=true')
        q('mode').select_option('split')
        q('apply').click()
        tab('nodes')
        q('refresh').click()
        tab('general')
        assert q('feedback').get_attribute('class')=='' and q('test').is_visible()
        page.set_viewport_size({'width':355,'height':790})
        for name in ['nodes','network','diagnostics']:
            tab(name)
            check('mobile-'+name)
        q('report').click()
        assert 'status=running' in q('output').text_content()
        with page.expect_download() as d:q('download').click()
        assert d.value.path().read_text()==q('output').text_content()
        check('log')
        page.evaluate('''() => {
            sample.stateError=true;sample.status='running';sample.nodes=[];
            document.getElementById('app').remove();
            const app=document.createElement('div');app.id='app';document.body.append(app);
            const view='''+source+''';view.mounted.call({$el:app,$i18n:{locale:'en'}})
        }''')
        assert q('enabled').is_enabled() and q('apply').is_disabled()
        assert q('boot').is_disabled()
        q('enabled').uncheck()
        assert page.evaluate('last.action')=='stop' and q('enabled').is_disabled()
        page.evaluate('''() => {
            Object.assign(sample,{stateError:false,status:'off',nodes:{},groups:{},active:''});
            sample.options.selected='';
            document.getElementById('app').remove();
            const app=document.createElement('div');app.id='app';document.body.append(app);
            const view='''+source+''';view.mounted.call({$el:app,$i18n:{locale:'en'}})
        }''')
        assert q('goImport').is_enabled() and q('enabled').is_disabled()
        page.evaluate('sample.nodes=[];sample.groups=[]')
        q('goImport').click()
        q('source').fill('https://example.org/second')
        q('import').click()
        assert q('group').input_value()=='sub2' and q('managed').input_value()=='three'
        q('use').click()
        assert not q('message').is_visible()
        assert q('selected').input_value()=='three' and q('enabled').is_enabled()
        assert q('nodeNotice').is_visible() and 'Apply to save' in q('nodePhase').text_content()
        height=q('nodeNotice').bounding_box()['height']
        assert 'Node 01' in q('nodeTarget').text_content()
        assert q('apply').is_enabled()
        q('apply').click()
        assert q('nodeNotice').get_attribute('data-phase')=='chosenOnly' and q('apply').is_disabled()
        assert q('nodeNotice').bounding_box()['height']==height
        assert not errors,errors
        if locale=='en':
            assert q('upgrade').is_enabled()
            page.evaluate("""() => {
                const orig=window.$request;
                window.accepted=[];
                window.$request=async (op,args)=>{
                    const req=JSON.parse(args[3].payload||'{}');
                    if(req.action==='checkUpgrade')return {available:!!window.newer,latest:'0.5.1'};
                    if(req.action==='upgrade'){accepted.push(req);sample.upgrade='upgradeDownload';return {upgrade:sample.upgrade}}
                    return orig(op,args);
                };
            }""")
            q('upgrade').click()
            assert 'No newer' in q('upgradeInfo').text_content()
            page.evaluate('window.newer=true')
            page.once('dialog',lambda dialog:dialog.dismiss())
            q('upgrade').click()
            assert page.evaluate('accepted.length')==0
            page.once('dialog',lambda dialog:dialog.accept())
            q('upgrade').click()
            assert q('enabled').is_disabled() and q('upgrade').is_disabled()
            assert page.evaluate('accepted')==[{'action':'upgrade','id':'0.5.1'}]
            page.evaluate("sample.upgrade='upgradeVerify'")
            page.get_by_text('Package verification failed.',exact=False).wait_for()
            assert q('upgrade').is_enabled()
            page.once('dialog',lambda dialog:dialog.accept())
            q('upgrade').click()
            page.evaluate("sample.upgrade='upgradeDone';sample.version='0.5.1'")
            page.get_by_text('Reload',exact=True).wait_for()
            assert q('version').text_content()=='v0.5.1'
        print(locale,'ok')
        page.close()
    # Other routers list the nodes, test them and may replace a node that fails.
    for locale in ['zh-cn','en']:
        page=browser.new_page(viewport={'width':375,'height':812})
        page.set_default_timeout(4000)
        errors=[]
        page.on('pageerror',lambda e:errors.append(e))
        page.set_content('<meta charset="utf-8"><style>body{background:#ebecf1;margin:12px}</style><div id="app"></div>')
        page.evaluate("""() => {
            window.$getCookie = () => 'fixture';
            window.calls=[];window.ms={one:182,two:0,three:95};window.gate=null;
            const interval=window.setInterval.bind(window);
            window.setInterval=(fn,delay,...args)=>{
                if(delay===15000){window.refreshState=fn;return 0}
                return interval(fn,delay,...args);
            };
            window.sample={full:true,standby:'',active:'香港 01',version:'0.2.0',core:'26.12.22',status:'running',
             nodes:[{id:'one',name:'香港 01',group:'sub1'},{id:'two',name:'Test <b>1</b>',group:'sub1'},{id:'three',name:'日本 02',group:'manual',manual:true}],
             groups:[{id:'sub1',name:'example.org',updated:1781002800,count:2}],customGeo:false,geo:{ip:'0b2d80b71c59',site:'b8c5706889a8',updated:1781003100,ips:12,sites:1573,from:''},
             options:{selected:'one',mode:'split',local:'223.5.5.5',remote:'1.1.1.1',direct:'',proxy:'',fallback:'proxy',udp:true,dnsTCP:false,quic:false,ipv6:'block',failover:false,boot:true,delay:10,fetch:'auto',nodesEvery:0,geoEvery:0,hour:4,geositeURL:'',geoipURL:''}};
            window.$request=async (action,[cookie,obj,op,data])=>{
                const last=op==='action'?JSON.parse(data.payload):{action:'state'};
                calls.push(last);
                if(last.action==='try'){if(gate)await gate;return ms[last.id]==='core'?{error:'core'}:ms[last.id]===undefined?{error:'invalidNode'}:{ms:ms[last.id]}}
                if(last.action==='subscription')return {source:'https://example.org/token'};
                if(last.action==='detail'&&last.id==='four')return {node:{ID:last.id,Host:'node.example.org',Port:443,Name:'韩国 03',Fingerprint:'chrome',SNI:'example.org',Kind:'trojan',Security:'tls',UUID:'secret'},manual:true,protocol:'Trojan · TLS · WebSocket',classic:false,slow:true};
                if(last.action==='detail')return {node:{ID:last.id,Host:'node.example.org',Port:443,Name:'日本 02',Fingerprint:'chrome'},manual:true};
                if(last.action==='use'){sample.options={...sample.options,selected:last.id};sample.active=sample.nodes.find(n=>n.id===last.id).name;sample.standby='';return {...sample,restarting:sample.status==='running'}}
                if(last.action==='apply'){
                 if(last.options.proxy.includes('bad'))return {error:'entry',value:'geosite:bad'};
                 sample.options=last.options;
                }
                if(last.action==='import'){sample.nodes.push({id:'four',name:'韩国 03',group:'manual',manual:true,protocol:'Trojan · TLS · WebSocket',slow:true},{id:'old',name:'旧节点',group:'snapshot',snapshot:true});return {...sample,group:last.group,added:2,skipped:{slow:3,insecure:1}}}
                if(last.action==='geo')return {error:'geoEntry',value:'geosite:netflix'};
                if(last.action==='saveNode'){sample.nodes.push({id:'new',name:last.node.Name,manual:true,group:'manual'});return {...sample,focus:'new'}}
                if(last.action==='stop')sample.status='off';
                return JSON.parse(JSON.stringify(sample));
            }
        }""")
        mounted="""(locale)=>{ const view="""+source+""";window.view=view;view.mounted.call({$el:document.querySelector('#app'),$i18n:{locale}}) }"""
        page.evaluate(mounted,locale)
        q=lambda name:page.locator('.qlite #'+name)
        row=lambda name:page.locator('.node').filter(has_text=name)
        cell=lambda name:row(name).locator('[data-try]').text_content()
        def shot(label):
            assert not errors,errors
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'),label
            if screens:page.screenshot(path=f'{screens}/full-{locale}-{label}.png',full_page=True)
        assert q('nodeName').text_content()=='香港 01' and not q('selected').is_visible() and not q('addLinks').is_visible()
        assert q('failoverRow').is_visible() and not q('failoverHint').is_visible() and q('apply').is_disabled()
        # Bypass mode has the two lists as well, but no choice for everything else.
        assert not q('direct').is_visible()
        shot('general')
        q('exceptions').click()
        assert q('direct').is_visible() and q('listHint').is_visible() and not q('fallbackRow').is_visible()
        shot('exceptions')
        q('proxy').fill('geosite:bad')
        q('apply').click()
        assert q('feedback').get_attribute('class')=='warn' and 'geosite:bad' in q('feedback').text_content()
        q('proxy').fill('geosite:netflix')
        q('direct').fill('203.0.113.0/24')
        q('apply').click()
        assert page.evaluate("calls.at(-1).options.proxy+calls.at(-1).options.direct")=='geosite:netflix203.0.113.0/24' and q('apply').is_disabled()
        q('mode').select_option('custom')
        assert q('fallbackRow').is_visible() and q('direct').is_visible() and not q('exceptions').is_visible()
        q('mode').select_option('global')
        assert not q('direct').is_visible()
        q('mode').select_option('split')
        assert q('proxy').input_value()=='geosite:netflix' and q('apply').is_disabled()
        page.locator('[data-tab=network]').click()
        assert 'Lite' not in q('geoState').text_content() and '1573' in q('siteVer').text_content() and 'SHA' not in q('siteLabel').text_content()
        # Updates by schedule. The time only matters once there is one.
        assert q('fetch').input_value()=='auto' and not q('hourRow').is_visible() and not q('autoHint').is_visible()
        q('nodesEvery').select_option('7')
        q('hour').select_option('23')
        q('fetch').select_option('proxy')
        assert q('autoHint').is_visible()
        shot('updates')
        q('apply').click()
        assert page.evaluate("(o=>[o.nodesEvery,o.geoEvery,o.hour,o.fetch].join())(calls.at(-1).options)")=='7,0,23,proxy' and q('apply').is_disabled()
        q('ownRules').locator('summary').click()
        q('geositeURL').fill('https://rules.example.org/geosite.dat')
        shot('own-rules')
        q('update').click()
        assert page.evaluate("calls.at(-1).action+calls.at(-1).options.geositeURL")=='geohttps://rules.example.org/geosite.dat'
        assert 'geosite:netflix' in q('message').text_content()
        shot('geo')
        page.locator('[data-tab=general]').click()
        q('change').click()
        assert page.locator('.node').count()==3 and page.locator('#rows h3').count()==2 and not page.locator('#rows b').count()
        assert row('香港 01').locator('em').count()==1 and row('日本 02').locator('em').count()==0
        # The node in use has no button to use it.
        assert row('香港 01').locator('button').count()==2 and row('日本 02').locator('button').count()==3
        assert not q('groupNodes').is_visible() and q('source').input_value()=='https://example.org/token'
        shot('list')
        q('testAll').click()
        page.wait_for_function("calls.filter(c=>c.action==='try').length===3")
        page.wait_for_timeout(100)
        assert page.evaluate("calls.filter(c=>c.action==='try').map(c=>c.id).join()")=='one,two,three'
        assert cell('香港 01')=='182 ms' and cell('日本 02')=='95 ms' and 'ms' not in cell('Test <b>')
        assert 'danger' in row('Test <b>').locator('[data-try]').get_attribute('class')
        shot('tested')
        # A node that the core refuses does not end the test of the others.
        page.evaluate("()=>{calls.length=0;ms.two='core';ms.three=96}")
        q('testAll').click()
        page.wait_for_function("calls.filter(c=>c.action==='try').length===3")
        page.wait_for_timeout(100)
        assert cell('日本 02')=='96 ms' and 'danger' in row('Test <b>').locator('[data-try]').get_attribute('class') and 'Xray' in q('message').text_content()
        page.evaluate("()=>{ms.two=0;ms.three=95}")
        q('testAll').click()
        page.wait_for_function("calls.filter(c=>c.action==='try').length===6")
        page.wait_for_timeout(100)
        assert cell('日本 02')=='95 ms' and not q('message').is_visible()
        # One after the other, and stopping keeps what is known.
        page.evaluate("()=>{calls.length=0;gate=new Promise(r=>window.open_gate=r)}")
        q('testAll').click()
        page.wait_for_timeout(100)
        assert page.evaluate("calls.length")==1 and cell('香港 01')=='…' and cell('日本 02')=='95 ms'
        q('testAll').click()
        page.evaluate("open_gate();gate=null")
        page.wait_for_timeout(150)
        assert page.evaluate("calls.length")==1 and cell('香港 01')=='182 ms' and cell('日本 02')=='95 ms'
        # Single tests wait for each other as well.
        page.evaluate("()=>{calls.length=0;gate=new Promise(r=>window.open_gate=r)}")
        for name in ['日本 02','香港 01']:row(name).locator('[data-try]').click()
        page.wait_for_timeout(100)
        assert page.evaluate("calls.map(c=>c.id).join()")=='three' and cell('香港 01')=='…'
        page.evaluate("open_gate();gate=null")
        page.wait_for_timeout(150)
        assert page.evaluate("calls.map(c=>c.id).join()")=='three,one' and cell('香港 01')=='182 ms'
        page.evaluate("calls.length=0;calls.push({id:'one'})")
        # The search narrows both the list and the test.
        q('find').fill('日本')
        assert page.locator('.node').count()==1
        q('testAll').click()
        page.wait_for_timeout(150)
        assert page.evaluate("calls.map(c=>c.id).join()")=='one,three'
        q('find').fill('nothing')
        assert q('empty').is_visible()
        q('find').fill('')
        # Switching sends only the node, even with other changes pending.
        page.locator('[data-tab=general]').click()
        q('mode').select_option('global')
        q('failover').check()
        assert q('failoverHint').is_visible()
        q('change').click()
        page.evaluate("calls.length=0")
        target=row('日本 02')
        target.scroll_into_view_if_needed()
        assert q('nodeNotice').get_attribute('data-phase')=='active'
        height=q('nodeNotice').bounding_box()['height']
        top=target.bounding_box()['y']
        target.locator('button').nth(1).click()
        assert not q('message').is_visible() and abs(target.bounding_box()['y']-top)<1
        assert q('nodeNotice').get_attribute('data-phase')=='switching'
        assert q('nodeNotice').bounding_box()['height']==height
        page.wait_for_function("calls.some(c=>c.action==='state')",timeout=6000)
        page.wait_for_timeout(150)
        first=page.evaluate("calls[0]")
        assert first=={'action':'use','id':'three'} and row('日本 02').locator('em').count()==1 and row('香港 01').locator('em').count()==0
        assert not q('message').is_visible() and abs(target.bounding_box()['y']-top)<1
        assert q('nodeNotice').get_attribute('data-phase')=='active'
        assert '日本 02' in q('nodeTarget').text_content() and q('nodeNotice').bounding_box()['height']==height
        page.locator('[data-tab=general]').click()
        assert q('mode').input_value()=='global' and q('failover').is_checked() and q('apply').is_enabled() and q('nodeName').text_content()=='日本 02'
        q('apply').click()
        assert page.evaluate("calls.at(-1).options.failover&&calls.at(-1).options.selected==='three'") and q('apply').is_disabled()
        # An automatic update may move to another node while the page is open.
        if locale=='en':
            page.evaluate("sample.options={...sample.options,selected:'two'};sample.active='Test <b>1</b>'")
            q('mode').select_option('custom')
            page.evaluate("refreshState()")
            assert 'Test <b>1</b>' in q('active').text_content() and q('nodeName').text_content()=='Test <b>1</b>' and q('mode').input_value()=='custom'
            q('apply').click()
            assert page.evaluate("calls.at(-1).options.selected")=='two'
            page.evaluate("sample.options={...sample.options,selected:'three',mode:'global'};sample.active='日本 02'")
        # Off is a saved selection, not an active connection. Keep the list still.
        page.evaluate("sample.status='off';sample.options.selected='three';sample.standby=''")
        page.evaluate("(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}",locale)
        page.locator('[data-tab=nodes]').click()
        target=row('香港 01')
        target.scroll_into_view_if_needed()
        top=target.bounding_box()['y']
        target.locator('button.nodeAction').click()
        assert q('nodeNotice').get_attribute('data-phase')=='chosenOnly'
        assert '香港 01' in q('nodeTarget').text_content() and q('nodeNotice').bounding_box()['height']==height
        assert not q('message').is_visible() and abs(target.bounding_box()['y']-top)<1
        shot('selected-off')
        page.evaluate("sample.nodes.find(n=>n.name==='香港 01').name='香港 01'.repeat(50)")
        page.evaluate("(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}",locale)
        page.locator('[data-tab=nodes]').click()
        assert q('nodeTarget').evaluate('n=>n.scrollWidth>n.clientWidth')
        assert q('nodeNotice').bounding_box()['height']==height
        page.evaluate("sample.nodes.find(n=>n.name.startsWith('香港 01')).name='香港 01'")
        page.evaluate("sample.status='running';sample.options.selected='three';sample.active='日本 02'")
        # The rules for IPv6 can do less than the setting asks for.
        if locale=='en':
            for setting,state,shown in [('block','block','Blocked'),('proxy','proxy','Proxied'),('proxy','tcp','TCP proxied, UDP blocked'),('proxy','node','Limited, node IPv6 check failed'),
                                        ('proxy','block','Blocked, IPv6 proxy unavailable'),('block','off','Disabled on the router'),('direct','direct','Direct'),('block','','Waiting for IPv6 rules'),
                                        ('auto','unprotected','Unprotected'),('auto','block','Blocked, IPv6 proxy unavailable'),('auto','proxy','Proxied')]:
                page.evaluate("([setting,state])=>{sample.options.ipv6=setting;sample.ipv6=state}",[setting,state])
                page.evaluate("(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}",locale)
                page.wait_for_function("(shown)=>document.getElementById('app').shadowRoot.getElementById('ipv6Status').textContent===shown",arg=shown)
            page.evaluate("sample.options.ipv6='block';sample.ipv6='block'")
        # The node in use left the subscription. The page asks for another one while Q Lite runs.
        remount="(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}"
        page.evaluate("sample.nodes.push({id:'left',name:'日本 02',group:'snapshot',snapshot:true});sample.options.selected='left'")
        for status in ['off','running']:
            page.evaluate("(status)=>{sample.status=status}",status)
            page.evaluate(remount,locale)
            assert q('standbyNote').is_visible()==(status=='running'),status
        assert '%s' not in q('standbyNote').text_content() and '日本 02' in q('active').text_content()
        shot('gone')
        page.evaluate("sample.nodes.pop();sample.options.selected='three'")
        # The router changed to a standby node.
        page.evaluate("sample.standby='one'")
        page.evaluate("(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}",locale)
        assert '日本 02' in q('standbyNote').text_content() and '香港 01' in q('active').text_content()
        shot('standby')
        q('change').click()
        assert row('香港 01').locator('em').count()==1 and row('日本 02').locator('em').count()==1
        # Either can be chosen now.
        assert row('香港 01').locator('button').count()==3 and row('日本 02').locator('button').count()==3
        shot('standby-list')
        page.set_viewport_size({'width':930,'height':640})
        shot('wide')
        # A saved node shows up in the list instead of becoming a draft.
        row('日本 02').locator('button').nth(2).click()
        q('nName').fill('新节点')
        q('saveNode').click()
        assert row('新节点').is_visible() and q('message').is_visible()
        assert q('selected').input_value()=='three'
        page.locator('[data-tab=network]').click()
        q('remote').fill('9.9.9.9')
        q('apply').click()
        assert page.evaluate("calls.at(-1).options.selected")=='three'
        page.locator('[data-tab=nodes]').click()
        # Every subscription can be updated from the list, or next to its date below.
        page.evaluate("calls.length=0")
        q('group').select_option('sub1')
        page.wait_for_timeout(100)
        q('quick').click()
        page.wait_for_timeout(150)
        assert page.evaluate("calls.find(c=>c.action==='import')")=={'action':'import','group':'sub1','source':'','name':''}
        # Two reasons for the links that were left out.
        told=q('message').text_content()
        assert ' 4 (' in told and ' 3, ' in told and ' 1)' in told and 'skip_' not in told,told
        # Other protocols name themselves, and say so when this router is slow with them.
        kind='Trojan · TLS · WebSocket'
        assert not row('日本 02').locator('small').count() and row('韩国 03').locator('small').text_content().startswith(kind+' · ')
        shot('protocols')
        row('韩国 03').locator('button').nth(2).click()
        assert q('protocol').text_content()==kind and q('slowHint').is_visible() and q('nameOnly').is_visible() and not q('fpHint').is_visible()
        assert q('nSNI').input_value()=='example.org' and not q('nUUID').is_visible() and not q('nKey').is_visible() and not q('nFingerprint').is_visible()
        assert q('nHost').get_attribute('readonly') is not None and q('nName').is_editable()
        shot('other-protocol')
        q('back').click()
        row('日本 02').locator('button').nth(2).click()
        assert 'Vision' in q('protocol').text_content() and q('nUUID').is_editable() and q('nHost').is_editable() and not q('slowHint').is_visible() and not q('nameOnly').is_visible()
        q('back').click()
        page.evaluate("calls.length=0;sample.nodes=sample.nodes.filter(n=>n.id!=='old'&&n.id!=='four')")
        q('group').select_option('sub1')
        q('quick').click()
        page.wait_for_timeout(150)
        page.evaluate("calls.length=0;sample.nodes=sample.nodes.filter(n=>n.id!=='old'&&n.id!=='four')")
        assert page.locator('#rows h3 button').count()==1
        page.locator('#rows h3 button').click()
        page.wait_for_timeout(150)
        assert page.evaluate("calls.find(c=>c.action==='import')")=={'action':'import','group':'sub1','source':'','name':''}
        assert q('message').is_visible() and row('旧节点').is_visible()
        shot('updated')
        # Same selected and standby IDs. Refresh the list, keep unsaved inputs,
        # and report a failed reload even with only scheduled GEO updates on.
        page.evaluate("sample.nodes=sample.nodes.filter(n=>n.id!=='old');refreshState()")
        assert row('旧节点').count()==0
        page.locator('[data-tab=general]').click()
        q('failover').uncheck()
        page.locator('[data-tab=network]').click()
        q('nodesEvery').select_option('0')
        q('geoEvery').select_option('1')
        q('apply').click()
        q('remote').fill('8.8.8.8')
        page.evaluate("sample.status='core';refreshState()")
        assert q('remote').input_value()=='8.8.8.8'
        page.locator('[data-tab=general]').click()
        assert not q('enabled').is_checked() and 'Xray' in q('status').text_content()
        page.evaluate("sample.nodes=[];sample.groups=[];sample.standby='';sample.options.selected='';sample.active='';sample.status='off'")
        page.evaluate("(locale)=>{document.getElementById('app').remove();const app=document.createElement('div');app.id='app';document.body.append(app);view.mounted.call({$el:app,$i18n:{locale}})}",locale)
        assert q('addLinks').is_visible() and not q('nodeRow').is_visible()
        page.locator('[data-tab=nodes]').click()
        assert not q('list').is_visible() and q('addGroup').is_visible()
        assert q('nodeNotice').get_attribute('data-phase')=='none'
        shot('empty')
        assert not errors,errors
        print(locale,'list ok')
        page.close()
    # New features work in LuCI and GL through the same component. A local
    # mock origin enables Web Crypto without contacting any external service.
    page=browser.new_page(viewport={'width':355,'height':790},accept_downloads=True)
    page.set_default_timeout(6000)
    errors=[]
    page.on('pageerror',lambda e:errors.append(e))
    page.route('https://qlite.test/**',lambda route:route.fulfill(content_type='text/html',body='<meta charset="utf-8"><div id="app"></div>'))
    page.goto('https://qlite.test/')
    page.evaluate("""() => {
        window.calls=[];window.$getCookie=()=> 'fixture';
        window.setInterval=(fn,delay)=>{if(delay===15000)window.refreshState=fn;return 0};
        window.hidden=false;
        Object.defineProperty(document,'hidden',{get:()=>window.hidden,configurable:true});
        window.sample={full:false,active:'Node 1',standby:'',status:'running',version:'0.6.1',core:'test',ipv6:'node',
            groups:[{id:'home',name:'Home',count:1,updated:1}],nodes:[{id:'one',name:'Node 1',group:'home'}],
            geo:{},options:{selected:'one',mode:'split',local:'223.5.5.5',remote:'1.1.1.1',direct:'',proxy:'',fallback:'proxy',
                udp:true,dnsTCP:false,quic:false,ipv6:'auto',failover:false,boot:false,delay:10,fetch:'auto',nodesEvery:0,
                geoEvery:0,hour:4,geositeURL:'',geoipURL:'',failoverGroup:'',failoverFast:false,lans:'',clients:''}};
        window.raw=JSON.stringify({format:'qlite/1',state:{secret:'private-token',padding:'x'.repeat(16000)}});
        window.restored='';
        window.$request=async (op,args)=>{
            const req=JSON.parse(args[3].payload||'{"action":"state"}');
            calls.push(req);
            switch(req.action){
             case 'health': return {status:sample.status,ipv6:sample.ipv6,selected:sample.options.selected,standby:sample.standby,
                                    version:sample.version,lastSwitch:sample.lastSwitch};
             case 'diagnostics': return {arch:'aarch64_generic',board:'vendor,router',model:'<b>Router</b>',firmware:'OpenWrt',
                target:'rockchip/armv8',full:sample.full,ramKiB:1024,totalKiB:262144,freeKiB:12000,tmpKiB:30000,
                firewall:'nft',tproxy:false,ipFull:true,lan:'br-lan',lanNames:'lan guest',ipv6:sample.ipv6,status:sample.status};
             case 'apply':sample.options=req.options;break;
             case 'stop':sample.status='off';break;
             case 'backup':{
                const first=req.id==='0';
                return {id:first?'cursor':'',source:first?btoa(raw).slice(0,18432):btoa(raw).slice(18432),
                        hash:(!first&&window.changed)?'changed':'snapshot'};
             }
             case 'restore':
                if(req.name==='more'&&req.id===''&&req.source.length===18432){restored=req.source;return {id:'ticket'}}
                if(req.name==='confirm'&&req.id==='ticket'){
                    restored+=req.source;sample.options.remote='9.9.9.9';return {restored:true};
                }
                return {error:'backupInvalid'};
            }
            return structuredClone(sample);
        };
    }""")
    page.evaluate("""() => {
        const view="""+source+""";
        window.mountView=()=>{
          window.dispose?.();
          document.getElementById('app').replaceWith(Object.assign(document.createElement('div'),{id:'app'}));
          const widget={$el:document.getElementById('app'),$i18n:{locale:'en'}};
          view.mounted.call(widget);window.dispose=widget.qDispose;
        };
        mountView();
    }""")
    q=lambda name:page.locator('.qlite #'+name)
    def tab(name):
        page.locator('[data-tab="'+name+'"]').click()
    assert not q('clientPanel').is_visible()
    assert 'Limited' in q('ipv6Status').text_content()
    tab('network')
    assert q('ipv6').input_value()=='auto' and 'firmware' in q('ipv6Hint').text_content()
    q('remote').fill('8.8.4.4')
    page.evaluate("async()=>{calls.length=0;hidden=true;await refreshState();hidden=false;await refreshState()}")
    assert page.evaluate("calls.map(c=>c.action)")==['health']
    page.evaluate("async()=>{sample.ipv6='proxy';await refreshState()}")
    assert q('remote').input_value()=='8.8.4.4' and q('ipv6Status').text_content()=='Proxied'
    tab('diagnostics')
    q('devicePanel').locator('summary').click()
    page.get_by_text('aarch64_generic',exact=False).wait_for()
    assert 'br-lan' in q('deviceStats').text_content() and '256.0 MiB' in q('deviceStats').text_content()
    assert '<b>Router</b>' in q('deviceStats').text_content() and not q('deviceStats').locator('b').count()
    assert 'kmod-nft-tproxy' in q('deviceTips').text_content()
    page.evaluate("sample.ipv6='unprotected'")
    q('readDevice').click()
    assert 'Disable LAN IPv6' in q('deviceTips').text_content()
    page.evaluate("sample.ipv6='off'")
    q('readDevice').click()
    assert 'Disable LAN IPv6' not in q('deviceTips').text_content()
    page.evaluate("sample.ipv6='proxy'")
    q('backupPanel').locator('summary').click()
    assert q('restoreBackup').is_disabled() and q('stopBeforeRestore').is_visible()
    assert q('encrypt').is_checked()
    assert page.evaluate('document.documentElement.scrollWidth<=innerWidth')
    page.evaluate("sample.full=true;mountView()")
    q('clientPanel').locator('summary').click()
    q('lans').fill('lan guest')
    q('addClient').click()
    rules=q('clientRules').locator('.clientRule')
    rules.first.locator('input').fill('192.168.8.0/24')
    q('addClient').click()
    rules.last.locator('input').fill('02:11:22:33:44:55')
    rules.last.locator('select').select_option('global')
    rules.last.get_by_role('button',name='Move up').click()
    q('addClient').click()
    rules.last.locator('input').fill('fd00::5')
    rules.last.locator('select').select_option('default')
    assert q('clientCount').text_content()=='3'
    q('failover').check()
    q('failoverGroup').select_option('home')
    q('failoverFast').check()
    page.evaluate("async()=>{sample.lastSwitch={at:1711111111,reason:'recover',result:'ok'};await refreshState()}")
    assert 'Core recovery' in q('lastSwitch').text_content()
    assert q('failoverGroup').input_value()=='home' and rules.count()==3
    assert page.evaluate('document.documentElement.scrollWidth<=innerWidth')
    q('apply').click()
    opts=page.evaluate("calls.at(-1).options")
    assert opts['lans']=='lan guest' and opts['failoverFast'] and opts['failoverGroup']=='home'
    assert opts['clients']=='02:11:22:33:44:55 global\n192.168.8.0/24 direct\nfd00::5 default'
    assert q('apply').is_disabled()
    rules.last.locator('button').last.click()
    q('failoverGroup').select_option('manual')
    q('apply').click()
    assert page.evaluate("sample.options.failoverGroup==='manual'&&!sample.options.clients.includes('fd00')")
    # The GL limit applies to the encoded bytes, not the character count.
    tab('network')
    q('remote').fill('例'*11000)
    q('apply').click()
    assert 'Too much data' in q('feedback').text_content()
    page.evaluate("sample.full=false;sample.status='off';mountView()")
    tab('diagnostics')
    q('backupPanel').locator('summary').click()
    q('backupPass').fill('browser-only-pass')
    q('repeatPass').fill('other-password')
    q('exportBackup').click()
    assert 'matching passwords' in q('backupNote').text_content()
    q('repeatPass').fill('browser-only-pass')
    page.evaluate("window.changed=true")
    q('exportBackup').click()
    assert 'Settings changed' in q('backupNote').text_content()
    page.evaluate("window.changed=false")
    with page.expect_download() as d:q('exportBackup').click()
    encrypted=d.value.path()
    assert 'private-token' not in encrypted.read_text() and 'qlite/1+aes-gcm' in encrypted.read_text()
    q('backupFile').set_input_files(encrypted)
    q('unlockPass').fill('a-wrong-password')
    q('restoreBackup').click()
    page.get_by_text('Incorrect password',exact=False).wait_for()
    assert not page.evaluate("calls.some(c=>c.action==='restore')")
    q('unlockPass').fill('browser-only-pass')
    page.once('dialog',lambda d:d.accept())
    q('restoreBackup').click()
    page.get_by_text('Settings restored.',exact=False).wait_for()
    assert page.evaluate("atob(restored)===raw && !JSON.stringify(calls).includes('browser-only-pass')")
    assert q('remote').input_value()=='9.9.9.9' and not q('unlockPass').input_value()
    q('encrypt').uncheck()
    page.evaluate("calls.length=0")
    page.once('dialog',lambda d:d.dismiss())
    q('exportBackup').click()
    assert not page.evaluate("calls.some(c=>c.action==='backup')")
    page.once('dialog',lambda d:d.accept())
    with page.expect_download() as d:q('exportBackup').click()
    assert d.value.path().read_text()==page.evaluate('raw')
    q('backupFile').set_input_files(d.value.path())
    page.once('dialog',lambda d:d.dismiss())
    q('restoreBackup').click()
    page.wait_for_function("!document.getElementById('app').shadowRoot.getElementById('restoreBackup').disabled")
    assert not page.evaluate("calls.some(c=>c.action==='restore')")
    assert not errors,errors
    print('Health, diagnostics, device policies and backup OK')
    # A large saved list can fit rpcd even when it exceeds the GL validator.
    page.evaluate("""(luci) => {
        window.calls=[];
        sample.status='off';
        sample.options.mode='custom';
        sample.options.direct='direct.example.net '.repeat(860);
        sample.options.proxy='proxy.example.org '.repeat(900);
        const rpc={declare:({method})=>payload=>window.$request('call',['','',method,{payload}])};
        const view=new Function('view','rpc','E','L',luci)({extend:v=>v},rpc,
            tag=>document.createElement(tag),{env:{lang:'en'},hasViewPermission:()=>true});
        const host=view.render();
        host.id='luci';
        document.body.append(host);
    }""",luci)
    page.locator('#luci #enabled').click()
    assert page.evaluate("calls.some(c=>c.action==='start' && JSON.stringify(c).length>32000)")
    assert not errors,errors
    print('LuCI payload limit OK')
    page.close()
    browser.close()
