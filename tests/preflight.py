"""Check which routers the installer accepts, and which package each one gets."""
from pathlib import Path
import os
import re
import shutil
import subprocess
import tempfile

script = (Path(__file__).resolve().parents[1] / 'scripts/preflight.sh').read_text()

busybox = shutil.which('busybox')
others = [p for p in os.environ['PATH'].split(os.pathsep) if not any(os.path.exists(f'{p}/{t}') for t in ('nft', 'iptables'))]


def check(arch, model, tools=('nft', 'iptables'), ui='luci', *, board='x', target='', flash=99999, ram=90000, broken=(), online=False, tmp_space=99999, tmpfs=False, total=128000, profile=False):
    with tempfile.TemporaryDirectory() as tmp:
        root, bin = Path(tmp), Path(tmp) / 'bin'
        bin.mkdir()
        for name in ('jsonfilter', 'ubus', 'ip', 'id', 'df', *tools):
            (bin / name).write_text({'id': '#!/bin/sh\necho 0\n', 'df': f'#!/bin/sh\nsize={flash}\n[ "$2" = /tmp ] && size={tmp_space}\necho x 0 0 "$size" 1% /\n'}.get(name, '#!/bin/sh\n'))
            if name == 'nft':
                (bin / name).write_text('#!/bin/sh\n[ "$*" = "-c -f -" ] && grep -q "table ip q_lite_try"\n')
            if name == 'iptables':
                (bin / name).write_text('#!/bin/sh\n[ "$1 $2 $3 $5" = "-w 3 -t -S" ] || exit 1\n'
                                        'case "$4" in filter|nat) ;; *) exit 1;; esac\n')
            if name in broken:
                (bin / name).write_text("#!/bin/sh\nexit 1\n")
            (bin / name).chmod(0o755)
        files = {'/proc/mounts': 'tmpfs /tmp tmpfs rw 0 0\n' if tmpfs else 'disk /tmp ext4 rw 0 0\n',
                 '/etc/openwrt_release': f"DISTRIB_ARCH='{arch}'\nDISTRIB_TARGET='{target}'\n", '/tmp/sysinfo/model': model + '\n', '/tmp/sysinfo/board_name': board + '\n',
                 '/etc/init.d/rpcd': '', '/etc/ssl/certs/ca-certificates.crt': 'x', '/proc/meminfo': f'MemTotal: {total} kB\nMemAvailable: {ram} kB\n'}
        text = (Path(__file__).resolve().parents[1] / 'install.sh').read_text() if online else script
        for name, body in files.items():
            path = root / ('files' + name)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
            path.chmod(0o755)
            text = text.replace(name, str(path))
        for name, path in (('luci', '/www/luci-static/resources'), ('gl', '/usr/lib/oui-httpd/rpc')):
            if ui == name:
                (root / ('files' + path)).mkdir(parents=True)
            text = text.replace(path, str(root / ('files' + path)))
        if profile:
            text += '\necho "tier $tier"; exit 0'
        args = [text, 'install.sh', '--check'] if online else [text + '\necho "platform $platform"']
        env = dict(os.environ, PATH=os.pathsep.join([str(bin), *others]))
        out = subprocess.run(['sh', '-c', *args], env=env, capture_output=True, text=True)
        if busybox:
            # ash can prefer built-in applets over the simulated root and disk commands in PATH.
            stubs = f'id() {{ "{bin}/id" "$@"; }}\ndf() {{ "{bin}/df" "$@"; }}\n'
            ash = subprocess.run([busybox, 'ash', '-c', stubs + args[0], *args[1:]],
                                 env=env, capture_output=True, text=True)
            assert (ash.returncode, ash.stdout) == (out.returncode, out.stdout), (
                board, model, out.stdout, ash.stdout, ash.stderr)
        return out.stdout.split('\n')[-2]


a53, qsdk = 'aarch64_cortex-a53', 'aarch64_cortex-a53_neon-vfpv4'
for model in ('GL-E750', 'GL-E750V2', 'GL-E750 V2'):
    assert check('mips_24kc', 'GL.iNet ' + model) == 'platform mips', model
# MIPS requires nft even if iptables is available.
assert check('mips_24kc', 'GL.iNet GL-E750', tools=('iptables',)) == 'Q ERROR nft'
for arch, model in (
    (a53, 'GL.iNet GL-MT3000'), (a53, 'GL.iNet GL-MT6000'),
    (qsdk, 'GL.iNet GL-BE3600'), (qsdk, 'GL.iNet GL-BE6500'),
    (qsdk, 'GL.iNet GL-BE9300'), (qsdk, 'GL.iNet BE9300'),
):
    assert check(arch, model) == 'platform arm64', model
assert check(a53, 'GL-MT3000', tools=('iptables',), ui='gl') == 'platform arm64'
assert check(a53, 'GL-MT3000', tools=()) == 'Q ERROR nft' and check(a53, 'GL-MT3000', ui='') == 'Q ERROR luci'
# Model and board name as in OpenWrt, for both sizes of flash and both flash layouts.
for model, board in (('Cudy TR3000 v1', 'cudy,tr3000-v1'), ('Cudy TR3000 256MB v1', 'cudy,tr3000-256mb-v1'),
                     ('Cudy TR3000 v1 (OpenWrt U-Boot layout)', 'cudy,tr3000-v1-ubootmod')):
    assert check(a53, model, tools=('nft',), board=board) == 'platform arm64', model
    assert check(a53, model, tools=('nft',), board=board, total=500000, profile=True) == 'tier full'
    assert check('mipsel_24kc', model, board=board) == 'Q ERROR model'
assert check(a53, 'Unknown', board='cudy,tr3000-v1') == 'platform arm64' and check(a53, 'Cudy TR3000 v1') == 'platform arm64'
for model, board in (('Cudy TR30001', 'cudy,tr30001'), ('Cudy WR3000 v1', 'cudy,wr3000-v1'), ('TR3000', 'x'), ('Cudy GL-MT3000', 'cudy,gl-mt3000')):
    assert check(a53, model, board=board) == 'Q ERROR model', model
assert check('mips_24kc', 'GL.iNet GL-MT3000') == 'Q ERROR model' and check(a53, 'Other') == 'Q ERROR model'
assert check('arm_cortex-a7', 'GL.iNet GL-MT3000') == 'Q ERROR model'

# Exercise every documented ID in both the shared probe and the live installer.
targets = {
    'mediatek/filogic': (a53, 'arm64'),
    'mediatek/mt7622': (a53, 'arm64'),
    'ramips/mt7621': ('mipsel_24kc', 'mipsel'),
    'qualcommax/ipq807x': (a53, 'arm64'),
    'ipq40xx/generic': ('arm_cortex-a7_neon-vfpv4', 'arm32'),
    'rockchip/armv8': ('aarch64_generic', 'arm64'),
}
catalog = (Path(__file__).resolve().parents[1] / 'docs/devices.md').read_text()
seen = set()
for section in catalog.split('\n## ')[1:]:
    target = section.split()[0]
    if target not in targets:
        continue
    arch, platform = targets[target]
    assert section.splitlines()[0].endswith(platform.upper())
    for board in re.findall(r'`([a-z0-9-]+,[a-z0-9-]+)`', section):
        assert board not in seen, board
        seen.add(board)
        assert check(arch, 'Unknown', board=board, target=target) == 'platform ' + platform, board
        assert check(arch, 'Unknown', board=board, target=target, online=True).startswith('检查通过'), board
        assert check(arch, 'Unknown', board=board, target='wrong/target') == 'Q ERROR model', board
        assert check('mips_24kc', 'Unknown', board=board, target=target) == 'Q ERROR model', board
assert seen == set(re.findall(r'([a-z0-9-]+,[a-z0-9-]+)(?=[|)])', script))
assert {'cudy,wr3000u-v1', 'tplink,er605-v2', 'tplink,tl-xdr6088', 'linksys,ea8300',
        'xiaomi,redmi-router-ax6s', 'xiaomi,ax3600', 'friendlyarm,nanopi-r5s'} <= seen

# A similar retail name, an alias, or the right CPU alone is insufficient.
for model, board in (
    ('Cudy TR3000 v1', 'cudy,tr3000-v2'), ('Cudy TR3000 v2', ''),
    ('Cudy WR3000U v1', ''), ('Cudy WR3000U v1', 'cudy,wr3000u-v1-extra'),
    ('TP-Link Archer AX23 v1', 'tplink,archer-ax23-v1'), ('TP-Link ER605 v2', 'tplink,er605-v1'),
    ('Xiaomi Mi Router 3G v2', 'xiaomi,mi-router-3g-v2'), ('E8450', 'linksys,e8450'),
):
    for arch in (a53, 'mipsel_24kc'):
        assert check(arch, model, board=board) == 'Q ERROR model', board
assert check('mips_siflower', 'Unknown', board='tplink,er605-v2') == 'Q ERROR model'
assert check(a53, 'Unknown', board='linksys,ea8300') == 'Q ERROR model'
assert check(a53, 'Unknown', board='openwrt,one', ui='gl') == 'Q ERROR luci'
assert check(a53, 'Unknown', board='tplink,archer-ax80-v1', total=512000, flash=49151).startswith('Q ERROR flash')
assert check(a53, 'Unknown', board='cudy,wr3000h-v1', online=True, flash=32768).startswith('Q ERROR flash')
assert check(a53, 'Unknown', board='tplink,be450', total=512000, flash=49152) == 'platform arm64'

# Coverage for cellular and travel routers, plus future IDs in either field.
for model in ('GL-XE300', 'GL-AR750S-Ext', 'GL-AR300M'):
    assert check('mips_24kc', model) == 'platform mips', model
for model in ('GL-X3000', 'GL-XE3000', 'GL-E5800', 'GL-X2000', 'GL-MT3600BE', 'GL-BE10000'):
    assert check(a53, 'GL.iNet ' + model) == 'platform arm64', model
assert check('aarch64_cortex-a72', 'Unknown', board='glinet,gl-xyz9000') == 'platform arm64'
assert check('aarch64_generic', 'GL.iNet GL-XYZ9000') == 'platform arm64'
assert check(a53, 'Other GL-MT3000') == 'Q ERROR model'
assert check(a53, 'GL-E750V2') == 'Q ERROR model'
for abi, model in [('mipsel_24kc', 'GL-MG1300'), ('mips_siflower', 'GL-SFT1200')]:
    for backend in ('nft', 'iptables'):
        assert check(abi, model, tools=(backend,)) == 'platform mipsel'
    assert check(abi, model, online=True).startswith('检查通过')
    assert check(abi, model, tools=()) == 'Q ERROR nft'
    assert check('mips_24kc', model) == 'Q ERROR model'
assert check('mips_siflower', 'Unknown', board='glinet,gl-sft1200') == 'platform mipsel'
assert check('mips_siflower', 'GL-MG1300') == 'Q ERROR model'
assert check('mipsel_24kc', 'GL-E750') == 'Q ERROR model'
assert check('mipsel_24kc', 'GL-MG1300', board='glinet,gl-e750') == 'Q ERROR model'
assert check('mipsel_24kc', 'GL-MT1300', flash=32768).startswith('Q ERROR flash')
assert check('mipsel_74kc', 'GL-MG1300') == 'Q ERROR arch'
assert check('arm_cortex-a7', 'GL-X2000') == 'Q ERROR model'
assert check('mips_24kc', 'GL-X750', flash=16384) == 'Q ERROR flash 16384 KiB available, 44800 KiB required'
assert check(a53, 'GL-X3000', ram=24575) == 'Q ERROR ram 24575 KiB available, 24576 KiB required'
assert check('mips_24kc', 'GL-XE300', broken=('nft',)) == 'Q ERROR nft'
assert check(a53, 'GL-X3000', broken=('nft',)) == 'platform arm64'
assert check(a53, 'GL-X3000', broken=('nft', 'iptables')) == 'Q ERROR iptables'

assert check(a53, 'GL Technologies, Inc. BE3600', board='qcom,ipq5332') == 'platform arm64'
assert check('mips_24kc', 'GL Technologies, Inc. GL-BE3600') == 'Q ERROR model'
assert check(a53, 'Other Technologies, Inc. BE3600') == 'Q ERROR model'
assert check(a53, 'GL-X3000', flash=44800, ram=24576) == 'platform arm64'
assert check(a53, 'GL-X3000', online=True, ram=41983, tmpfs=True) == 'Q ERROR ram 41983 KiB available, 41984 KiB required'
assert check(a53, 'GL-X3000', online=True, ram=41984, tmpfs=True).startswith('检查通过')
assert check(a53, 'GL-X3000', ram=24576, tmpfs=True) == 'platform arm64'
assert check(a53, 'GL-X3000', online=True, ram=32767) == 'Q ERROR ram 32767 KiB available, 32768 KiB required'
assert check(a53, 'GL-X3000', online=True, tmp_space=15599) == 'Q ERROR tmp 15599 KiB available, 18432 KiB required'

for model in ('GL-A1300', 'GL-AX1800', 'GL-AXT1800'):
    for abi in ('arm_cortex-a7', 'arm_cortex-a7_neon-vfpv4'):
        assert check(abi, model, tools=('iptables',)) == 'platform arm32'
        assert check(abi, model, tools=('nft',)) == 'platform arm32'
    assert check('mips_24kc', model) == 'Q ERROR model'
assert check('arm_cortex-a7', 'Unknown', board='glinet,gl-a1300') == 'platform arm32'
assert check('arm_cortex-a7', 'GL-AX1800', tools=()) == 'Q ERROR nft'
assert check('arm_cortex-a7', 'GL-E750') == 'Q ERROR model'
assert check('arm_cortex-a72', 'GL-AX1800') == 'Q ERROR arch'
assert check('arm_cortex-a7', 'GL-AXT1800', online=True).startswith('检查通过')
for abi, model in [('arm_cortex-a7', 'GL-AXT1800'), (a53, 'GL-MT3000'), ('mips_24kc', 'GL-E750'), ('mipsel_24kc', 'GL-MG1300')]:
    assert check(abi, model, total=196607, profile=True) == 'tier lite'
    assert check(abi, model, total=196608, ram=32768, profile=True) == 'tier full'
    assert check(abi, model, total=256000, flash=49151).startswith('Q ERROR flash')
