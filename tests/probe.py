"""Offline checks for the client probe. Do not connect to a real router."""
from pathlib import Path
import subprocess
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0,str(Path(__file__).resolve().parents[1]/'scripts'))
import qlite_probe as probe


class DelayedSocket:
    def __init__(self):
        self.pending=[]
        self.first=True

    def __enter__(self):
        return self

    def __exit__(self,*args):
        pass

    def connect(self,endpoint):
        assert endpoint==('stun.cloudflare.com',3478)

    def settimeout(self,value):
        assert 0 < value <= 2

    def send(self,data):
        self.pending.append(bytes.fromhex('0101')+data[2:])

    def recv(self,limit):
        if self.first:
            self.first=False
            raise TimeoutError()
        return self.pending.pop(0)


with patch.object(probe.socket,'socket',return_value=DelayedSocket()):
    assert ' 7/8 ' in probe.stun()

with tempfile.TemporaryDirectory() as d:
    tmp=Path(d)
    with patch.object(probe.sys,'platform','darwin'),patch.object(Path,'home',return_value=tmp):
        files=[probe.save_report(['test'],load) for load in (False,True,True)]
        assert len(set(files))==3
        assert all(f.parent==tmp/'Downloads' and f.read_text()=='test\n' for f in files)
    udp=tmp/'udp'
    udp.write_text('0: C0A82501:4C4E 8\n1: C0A82502:4C4E 15\n2: C0A82501:4C4C 2\n')
    # Run only the address-matching awk from the embedded remote command.
    awk=probe.SNAP.split(' awk -v lan=',1)[1].split('/proc/net/udp',1)[0]
    script='lan=192.168.37.1\nudp=$2\nawk -v lan='+awk+'"$1"'
    def counters(enabled):
        return subprocess.check_output(['sh','-c',script,'probe',str(udp),str(int(enabled))],text=True)
    result=counters(True)
    assert result.splitlines()==['UdpProxyDrops 8','UdpDnsDrops 2'],result
    assert counters(False).splitlines()==['UdpDnsDrops 2']
    udp.write_text(udp.read_text().replace('C0A82501','0125A8C0'))
    assert counters(True)==result
    assert counters(False).splitlines()==['UdpDnsDrops 2']
