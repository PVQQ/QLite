"""Offline router installer. Requires Python 3.9+ and OpenSSH."""
import argparse, hashlib, ipaddress, os, subprocess, sys, threading, time, zipfile
from pathlib import Path

def main():
    p=argparse.ArgumentParser(description="Q Lite")
    p.add_argument("address",type=ipaddress.IPv4Address,metavar="ROUTER_IP",help="路由器的局域网 IPv4 地址")
    p.add_argument("--port",type=int,default=22)
    mode=p.add_mutually_exclusive_group()
    mode.add_argument("--check",action="store_true",help="检查设备，不写入")
    mode.add_argument("--uninstall",action="store_true",help="卸载 Q Lite 并删除本插件的设置和订阅")
    a=p.parse_args()
    ip=a.address
    if not ip.is_private or ip.is_loopback or ip.is_unspecified or not 0<a.port<65536:
        p.error("请填写路由器的局域网 IPv4 地址和 SSH 端口")
    with zipfile.ZipFile(Path(sys.argv[0])) as z:
        payload=z.read('payload.tgz')
        if hashlib.sha256(payload).hexdigest()!=z.read('digest').decode():
            sys.exit('安装包损坏，请重新下载。')
        script=z.read('preflight.sh').decode()+'\n[ "$platform" = '+z.read('platform').decode()+' ] || fail package\n'
    if a.uninstall:
        script='set -eu; [ -x /usr/lib/q-lite/remove ]; exec /usr/lib/q-lite/remove'
    elif not a.check:
        script+="""
d=$(mktemp -d /usr/lib/.q-lite.XXXXXX)
trap 'if [ -d "$d/previous" ]; then echo "Q ERROR restore $d/previous"; else rm -rf "$d"; fi' EXIT
cd "$d"
echo "Q UPLOAD"
if [ "$tier" = lite ]; then
    tar xzf - pkg install.sh manifest || fail unpack
else
    tar xzf - || fail unpack
fi
echo "Q VERIFY"
sha256sum -c manifest >/dev/null || fail verify
if [ "$tier" = full ]; then
    sha256sum -c full/manifest >/dev/null || fail verify
fi
echo "Q SETUP"
sh install.sh
"""
    ssh=['ssh','-T','-p',str(a.port),'-o','ForwardAgent=no','-o','ClearAllForwardings=yes',
         '-o','ServerAliveInterval=12','-o','ServerAliveCountMax=5','-o','ConnectTimeout=12','root@'+str(ip),script]
    print("Q Lite · "+str(ip),flush=True)
    finish=threading.Event()
    def pulse():
        while not finish.wait(15):
            print("正在处理，请保持网线连接… 已用 %d 秒"%(time.monotonic()-start),flush=True)
    start=time.monotonic()
    threading.Thread(target=pulse,daemon=True).start()
    ok=False
    try:
        with subprocess.Popen(ssh,stdin=subprocess.PIPE,stdout=subprocess.PIPE,bufsize=0) as proc:
            for raw in proc.stdout:
                s=raw.decode('utf-8','replace').strip()
                if s.startswith('Q READY'):
                    _,_,arch,disk,mem=s.split()
                    print('%s · 闪存可用 %.1f MiB · 内存可用 %.1f MiB'%(arch,int(disk)/1024,int(mem)/1024),flush=True)
                    ok=a.check
                elif s=='Q UPLOAD':
                    print('上传并解压 %.1f MiB…'%(len(payload)/1048576),flush=True)
                    sent=0
                    while sent<len(payload):
                        count=proc.stdin.write(payload[sent:sent+65536])
                        if not count:raise BrokenPipeError()
                        if (sent+count)//1048576!=sent//1048576:
                            print('%d%%'%((sent+count)*100/len(payload)),flush=True)
                        sent+=count
                    proc.stdin.close()
                elif s=='Q VERIFY':print("校验本地安装文件…",flush=True)
                elif s=='Q SETUP':print("注册管理界面…",flush=True)
                elif s=='Q INSTALLED':
                    print('安装完成。刷新路由器后台，打开 APPLICATIONS → Q Lite，或 LuCI → 服务 → Q Lite。')
                    ok=True
                elif s=='Q REMOVED':
                    print('已卸载，已删除 Q Lite 的设置和订阅。');ok=True
                elif s.startswith(('Q ERROR','Q ROLLBACK','Q RESTORED')):print(s,flush=True)
            if proc.wait()!=0 or not ok:sys.exit('未收到完成确认，请根据上方信息检查设备。')
    finally:finish.set()
if __name__=='__main__':
    try:main()
    except KeyboardInterrupt:sys.exit('操作中断。')
    except (OSError,ValueError,zipfile.BadZipFile) as e:sys.exit('安装未完成 · '+type(e).__name__)
