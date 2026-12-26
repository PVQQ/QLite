"""Take the screenshots of the README from the real page, with made-up data."""
import gzip
import os
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import sync_playwright

from build import ROOT, VERSION, VERSIONS, make_views

OUT = ROOT / 'docs/images'
# None of this exists. The addresses are reserved for documentation.
NODES = [('hk1', '香港 01', '', 62), ('hk2', '香港 02', 'Shadowsocks · aes-128-gcm', 71), ('jp1', '日本 01', 'VLESS · TLS · Vision', 88),
         ('sg1', '新加坡 01', 'Hysteria2', 95), ('us1', '美国 01', 'Trojan · TLS', 0)]
STATE = {
    'full': True, 'standby': '', 'active': '香港 01', 'version': VERSIONS['arm64'], 'core': VERSION, 'status': 'running', 'ipv6': 'proxy', 'customGeo': False,
    'nodes': [{'id': i, 'name': name, 'group': 'sub', **({'protocol': protocol} if protocol else {})} for i, name, protocol, _ in NODES]
    + [{'id': 'home', 'name': '自建 VPS', 'group': 'manual', 'manual': True}],
    'groups': [{'id': 'sub', 'name': '示例订阅', 'updated': 1798164000, 'count': len(NODES)}],
    'geo': {'ip': 'a300ccbef788', 'site': '5a67d1b24133', 'updated': 1798164000, 'ips': 12, 'sites': 1573, 'from': ''},
    'options': {'selected': 'hk1', 'mode': 'split', 'local': '223.5.5.5', 'remote': '1.1.1.1', 'direct': 'example.cn\ngeosite:steam@cn', 'proxy': 'example.org\ngeosite:openai\ngeoip:telegram',
                'fallback': 'proxy', 'udp': True, 'dnsTCP': False, 'quic': False, 'ipv6': 'auto', 'failover': True, 'failoverGroup': 'sub', 'failoverFast': True,
                'lans': 'lan guest', 'clients': '192.168.8.20 direct\n02:11:22:33:44:55 global\n192.168.9.0/24 default', 'boot': True, 'delay': 10, 'fetch': 'auto',
                'nodesEvery': 1, 'geoEvery': 7, 'hour': 4, 'geositeURL': '', 'geoipURL': ''},
}
ANSWERS = """([state, ms]) => {
    window.$getCookie = () => '-';
    window.$request = async (_, [, , op, data]) => {
        const last = op === 'action' ? JSON.parse(data.payload) : {};
        if (last.action === 'diagnostics') return {
            model: 'Cudy TR3000', board: 'cudy,tr3000-v1', firmware: 'OpenWrt 24.10.3',
            target: 'mediatek/filogic', arch: 'aarch64_cortex-a53', full: true,
            ramKiB: 264192, totalKiB: 491520, freeKiB: 86016, tmpKiB: 215040,
            firewall: 'nft', tproxy: true, ipFull: true, lanNames: 'lan guest', lan: 'br-lan br-guest',
            status: state.status, ipv6: state.ipv6,
        };
        if (last.action === 'try') return {ms: ms[last.id]};
        if (last.action === 'check') return {tls: 'TLS 1.3', http: 204, ms: 186};
        if (last.action === 'subscription') return {source: 'https://example.org/sub/…'};
        return JSON.parse(JSON.stringify(state));
    };
}"""

with tempfile.TemporaryDirectory() as folder, sync_playwright() as pw:
    make_views(Path(folder))
    view = gzip.decompress(next(Path(folder).rglob('gl-sdk4-ui-q-lite.common.js.gz')).read_bytes()).decode()
    browser = pw.chromium.launch(executable_path=os.getenv('CHROMIUM', '/usr/bin/chromium'))
    # As wide as a phone, so that two fit next to each other and one fills a phone.
    page = browser.new_page(viewport={'width': 391, 'height': 900}, device_scale_factor=2, locale='zh-CN', timezone_id='Asia/Shanghai')
    page.set_default_timeout(4000)
    page.on('pageerror', lambda e: sys.exit(e))
    page.set_content('<meta charset="utf-8"><style>body{margin:0;background:#ebecf1}</style><div id="app"></div>')
    page.evaluate(ANSWERS, [STATE, {**{i: ms for i, _, _, ms in NODES}, 'home': 143}])
    page.evaluate("() => { const view=" + view + ";view.mounted.call({$el:document.querySelector('#app'),$i18n:{locale:'zh-cn'}}) }")
    q = lambda name: page.locator('.qlite #' + name)
    tab = lambda name: page.locator(f'[data-tab="{name}"]').click()

    def shot(name, first='.panel', last='.panel'):
        """The page from one element to another, with a frame, because README pages are white, too."""
        top, end = (page.locator(e).filter(visible=True).first.bounding_box() for e in (first, last))
        y = max(top['y'] - 10, page.locator('.panel').bounding_box()['y'])
        clip = {'x': 0, 'y': y, 'width': 391, 'height': end['y'] + end['height'] + 12 - y}
        page.evaluate("""c => {
            const frame = document.body.appendChild(document.createElement('div'));
            frame.id = 'frame';
            frame.style = `position:absolute;left:0;top:${c.y}px;width:${c.width}px;height:${c.height}px;box-shadow:inset 0 0 0 1px #cdd2e0`;
        }""", clip)
        page.screenshot(path=OUT / f'{name}.png', full_page=True, clip=clip, animations='disabled')
        page.evaluate("document.querySelector('#frame').remove()")

    OUT.mkdir(parents=True, exist_ok=True)
    q('test').click()
    q('ms').wait_for()
    rules = q('custom')
    rules.evaluate('e => e.open = false')
    shot('general', last='label:has(#boot)')
    rules.evaluate('e => e.open = true')
    shot('rules', '#custom', '#custom')
    rules.evaluate('e => e.open = false')
    q('clientPanel').evaluate('e => e.open = true')
    shot('clients', '#clientPanel', '#clientPanel')
    tab('nodes')
    q('testAll').click()
    page.get_by_text('143 ms').wait_for()
    shot('nodes', last='#list .links')
    shot('subscription', '#list h2', '#library')
    tab('network')
    shot('network', last='#ipv6Hint')
    shot('geo', '#network h2', '#autoHint')
    tab('diagnostics')
    q('devicePanel').evaluate('e => e.open = true')
    q('deviceStats').get_by_text('Cudy TR3000').wait_for()
    shot('diagnostics', '#devicePanel', '#devicePanel')
    browser.close()
