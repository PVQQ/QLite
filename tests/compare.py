"""Exercise the self-contained report viewer offline in a real browser."""
import os
from pathlib import Path
from playwright.sync_api import sync_playwright

def sample(sec, drops, events='', udp=True):
    enabled = str(udp).lower()
    return f"""Q Lite 0.1.1 / Xray-core 26.11.9
2026-12-21T07:01:{sec:02d}Z
state=running mode=global udp={enabled} quic=true boot=true
firewall_marker=true udp_marker={enabled}
MemAvailable=35431 KiB
Current UDP sockets (since start)
udp_proxy probe_capacity_bytes=2097152
udp_proxy queued_bytes=0 drops={drops}
udp_dns queued_bytes=0 drops=3
Since boot (router totals)
Tcp: RetransSegs=7
Udp: InErrors=400
Udp: RcvbufErrors=395
Recent events (UTC)
2026-12-21T07:00:00Z running ok
{events}"""

def current(sec, drops, udp=True):
    return (sample(sec,drops,udp=udp)
            .replace('0.1.1 / Xray-core 26.11.9','0.1.3 / Xray-core 26.11.9-udp64')
            .replace('mode=global','mode=split')
            .replace('\nMemAvailable=', ' cn_bypass=udp+tcp\nproxy_dns=udp\nMemAvailable='
                     if udp else ' cn_bypass=tcp\nproxy_dns=tcp\nMemAvailable='))

def txt(data):
    return {'name':'q-lite.txt','mimeType':'text/plain','buffer':data.encode()}

with sync_playwright() as pw:
    browser=pw.chromium.launch(executable_path=os.getenv('CHROMIUM','/usr/bin/chromium'))
    for locale in ['zh-CN','en','zh-TW','fr']:
        page=browser.new_page(locale=locale,viewport={'width':345,'height':800},offline=True)
        errors=[]
        page.on('pageerror',lambda exc: errors.append(exc))
        page.on('request', lambda req: errors.append(req.url) if not req.url.startswith('file:') else None)
        page.set_content((Path(__file__).resolve().parents[1]/'tools/compare.html').read_text(encoding='utf8'))
        def load(a,b=None,ok=False):
            page.set_input_files('#files',[txt(a)] if b is None else [txt(a),txt(b)])
            page.wait_for_selector('#result' if ok else '#error:not(:empty)',timeout=4000)
            assert not page.evaluate('document.documentElement.scrollWidth>innerWidth')
            assert page.locator('#result').is_visible()==ok
        a=sample(2,387)
        b=sample(52,389)
        load(b,a,True)
        assert page.locator('tbody tr td:last-child').all_text_contents()==['2','0','0','0','0']
        page.select_option('select',label='简体中文')
        assert page.locator('h2').inner_text()=='测试期间的变化'
        page.click('#reset')
        assert not page.locator('tbody tr').count()
        load(a)
        load(a,a)
        load(a,'not a report')
        load(a,b+' ' * 70000)
        load(a,sample(52,0))
        load(a,sample(52,389,'2026-12-21T07:01:07Z running ok'))
        load(a,b.replace('07:00:00Z running','06:00:00Z running'))
        load(a,b.replace('InErrors=400','InErrors=xx'))
        load(a,b.replace('drops=389','drops=18446744073709551616'))
        load(a,b.replace('drops=389','drops=-1'))
        load(a,b.replace('drops=389','drops=18446744073709551615'),True)
        assert page.locator('tbody tr').first.locator('td:last-child').inner_text()=='18446744073709551228'
        page.click('#reset')
        load(a,b.replace('mode=global','mode=split'))
        load(a,b.replace('udp_dns queued_bytes=0 drops=3',''),True)
        assert page.locator('tbody tr').nth(1).locator('td:last-child').inner_text()=='—'
        page.click('#reset')
        load(sample(1,1,udp=False),sample(5,2,udp=False),True)
        assert page.locator('tbody tr').count()==4
        page.click('#reset')
        a,b=current(2,387),current(52,389)
        load(b,a,True)
        assert page.locator('tbody tr td:last-child').all_text_contents()==['2','0','0','0','0']
        page.click('#reset')
        load(a,b.replace('cn_bypass=udp+tcp','cn_bypass=none'))
        assert '重新采集' in page.locator('#error').inner_text()
        load(a,b.replace('proxy_dns=udp','proxy_dns=tcp-after-probe'))
        assert '重新采集' in page.locator('#error').inner_text()
        load(a,b.replace('udp_marker=true','udp_marker=false'))
        load(a,b.replace('proxy_dns=udp','proxy_dns=unknown'))
        load(a,b+'proxy_dns=udp\n')
        load(current(2,1,False),current(52,2,False),True)
        assert page.locator('tbody tr').count()==4
        assert not errors,errors
        page.close()
        print(locale,'ok')
    browser.close()
