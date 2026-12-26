"""Build the router packages and the offline SSH installers."""
import argparse
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT=Path(__file__).resolve().parents[1]
OUT=ROOT/'build'
VERSION='26.12.22'
def categories(data):
    """Count the entries of a rule file, which is a list of tagged lengths."""
    count=pos=0
    while pos<len(data):
        assert data[pos]==10,'not a rule file'
        pos+=1;size=shift=0
        while True:
            byte=data[pos];pos+=1
            size|=(byte&127)<<shift;shift+=7
            if byte<128:break
        count+=1;pos+=size
    assert pos==len(data)
    return count

VERSIONS={'mipsel':'0.6.0','mips':'0.6.0','arm32':'0.6.0','arm64':'0.6.0'}
def digest(b):return hashlib.sha256(b).hexdigest()
def text(name):return (ROOT/name).read_text(encoding='utf8')
def write(p,b):
    p.parent.mkdir(parents=True,exist_ok=True)
    p.write_bytes(b if isinstance(b,bytes) else b.encode('utf8'))

def make_views(ui):
    rows=[r.split('\t') for r in text('ui/labels.tsv').splitlines()]
    if any(len(r)!=4 for r in rows):raise ValueError('missing translation')
    labels={r[0]:r[1:] for r in rows}
    if len(rows)!=len(labels):raise ValueError('duplicate label')
    html='<style>'+text('ui/style.css')+'</style>'+text('ui/page.html')
    app=text('ui/app.js').replace('__LABELS__',json.dumps(labels,ensure_ascii=False)).replace('__PAGE__',json.dumps(html,ensure_ascii=False))
    luci=text('ui/luci.js').replace('__APP__',app)
    gl=text('ui/gl.js').replace('__APP__',app)
    write(ui/'www/luci-static/resources/view/q-lite.js',luci)
    write(ui/'www/views/gl-sdk4-ui-q-lite.common.js.gz',gzip.compress(gl.encode(),mtime=0))
    for locale in ['en','zh-cn','zh-tw']:
        write(ui/f'www/i18n/gl-sdk4-ui-q-lite.{locale}.json',json.dumps({'menu_q-lite':'Q Lite'}))

def prepare(temp,archive,platform):
    pkg=temp/'pkg'
    ui=pkg/'ui'
    shutil.copytree(ROOT/'root',ui)
    for f in (ui/'usr/lib/q-lite').iterdir():f.rename(pkg/f.name)
    (ui/'usr/lib/q-lite').rmdir()
    make_views(ui)
    write(pkg/'installer-v2', '1\n')
    write(pkg/'upgrade.sh', text('scripts/upgrade.sh').replace('@CHECKS@', text('scripts/preflight.sh').rstrip()))
    shutil.copy(ROOT/'scripts/install.sh',temp)
    shutil.copy(ROOT/'LICENSE',pkg/'COPYING')
    shutil.copy(ROOT/'NOTICE',pkg/'NOTICE')
    goroot=subprocess.check_output(['go','env','GOROOT'],text=True).strip()
    shutil.copy(Path(goroot)/'LICENSE',pkg/'GO-LICENSE')
    shutil.copy(ROOT/'rules/geoip.dat',pkg)
    # All targets ship the same two profiles. Lite extraction skips full/.
    ip=(pkg/'geoip.dat').read_bytes()
    for dest,source in [(pkg,'geosite.dat'),(temp/'full','geosite-full.dat')]:
        site=(ROOT/'rules'/source).read_bytes()
        write(dest/'geosite.dat',site)
        rules=dict(ip=digest(ip)[:12],ips=categories(ip),site=digest(site)[:12],sites=categories(site))
        write(dest/'geo.json',json.dumps(rules))
    if __package__:
        from .core import build_core,PLATFORMS
    else:
        from core import build_core,PLATFORMS
    build_core(pkg, archive, platform)
    subprocess.run(['go','build','-mod=readonly','-trimpath','-buildvcs=false',f'-ldflags=-s -w -buildid= -X main.version={VERSIONS[platform]} -X main.platform={platform} -X main.coreVersion={VERSION}','-o',str(pkg/'control'),'./cmd/q-lite'],cwd=ROOT,check=True,
                   env=dict(os.environ,CGO_ENABLED='0',GOOS='linux',**PLATFORMS[platform][0]))
    common=[temp/'install.sh',*(f for f in pkg.rglob('*') if f.is_file())]
    for folder,files in [(temp,sorted(common)),(temp/'full',sorted((temp/'full').iterdir()))]:
        write(folder/'manifest',''.join(f'{digest(f.read_bytes())}  {f.relative_to(temp)}\n' for f in files))
    def normalize(info):
        info.uid=info.gid=info.mtime=0
        info.uname=info.gname='root'
        info.mode=0o755 if info.isdir() or info.name in ('pkg/control','pkg/xray','pkg/run','pkg/firewall','pkg/firewall6','pkg/remove','pkg/ui/usr/libexec/rpcd/q-lite','pkg/ui/etc/init.d/q-lite') else 0o644
        return info
    payload=io.BytesIO()
    with tarfile.open(mode='w',fileobj=payload,format=tarfile.USTAR_FORMAT) as tar:
        for f in sorted(temp.iterdir()):tar.add(f,arcname=f.name,filter=normalize)
    return gzip.compress(payload.getvalue(),compresslevel=9,mtime=0)

def main():
    p=argparse.ArgumentParser()
    p.add_argument('--xray-source',type=Path,help='pinned Xray-core source tarball')
    p.add_argument('--platform',choices=VERSIONS,help='build one package only')
    p.add_argument('--release',action='store_true',help='sync GEO and README before building release candidates')
    a=p.parse_args()
    if a.release:
        from sync_geo import sync
        sync()
    OUT.mkdir(exist_ok=True)
    for platform in VERSIONS:
        label=platform.upper()
        if a.platform not in (None,platform):continue
        with tempfile.TemporaryDirectory() as d:
            payload=prepare(Path(d),a.xray_source,platform)
        path=OUT/f'q-lite-{platform}.tgz'
        write(path,payload)
        print(digest(payload),path.name,len(payload))
        path=OUT/f'Q-Lite-{label}.pyz'
        with zipfile.ZipFile(path,'w') as z:
            for k,v in [('__main__.py',text('scripts/offline.py')),('preflight.sh',text('scripts/preflight.sh')),('platform',platform),('payload.tgz',payload),('digest',digest(payload))]:
                z.writestr(zipfile.ZipInfo(k),v)
        print(digest(path.read_bytes()),path.name,path.stat().st_size)
if __name__=='__main__':main()
