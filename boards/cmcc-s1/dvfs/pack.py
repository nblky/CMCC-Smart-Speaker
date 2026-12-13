"""Pack a self-contained S1 Linux RAM diagnostic. The kernel cannot mount NAND."""
import argparse
import gzip
import hashlib
import runpy
import shutil
import subprocess
from pathlib import Path

from analyze import BL301_TOPS, STOCK, bl301_profile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('output', type=Path)
parser.add_argument('--thermal-test', action='store_true', help='Thermal trips and watchdog reset at up to 1200 MHz')
parser.add_argument('--bl301-top', type=int, choices=BL301_TOPS, help='Match a compiled BL301 RAM profile')
parser.add_argument('--audio-rootfs', type=Path, help='S1 Buildroot cpio for silent duplex and ADC checks')
parser.add_argument('--mhu-cpu', type=int, choices=range(4), help='Route both SCPI mailbox IRQs to this CPU')
args = parser.parse_args()
if args.audio_rootfs and (args.thermal_test or not args.bl301_top):
    parser.error('Audio requires a BL301 profile without fault injection')
here = args.output
config = set((here / 'kernel/.config').read_text().splitlines())
required = {
    '# CONFIG_MTD_NAND_MESON is not set', 'CONFIG_CPU_FREQ_DEFAULT_GOV_POWERSAVE=y',
    'CONFIG_CPU_FREQ_GOV_PERFORMANCE=y', 'CONFIG_ARM_SCPI_CPUFREQ=y',
    'CONFIG_SENSORS_ARM_SCPI=y', 'CONFIG_ARM_PMU=y', 'CONFIG_ARM_PMUV3=y',
    'CONFIG_PERF_EVENTS=y', 'CONFIG_RD_GZIP=y', 'CONFIG_GENERIC_IRQ_EFFECTIVE_AFF_MASK=y',
}
if args.thermal_test:
    required.update({'CONFIG_THERMAL_EMULATION=y', 'CONFIG_CPU_FREQ_THERMAL=y',
                     'CONFIG_MESON_GXBB_WATCHDOG=y'})
if required - config:
    parser.error(f'Missing RAM diagnostic kernel settings: {sorted(required - config)}')
board = Path(__file__).resolve().parents[1]
pack = runpy.run_path(str(board / 'post-image.py'))['android_boot_image']
dtb = here / 'diag.dtb'
shutil.copyfile(here / 'kernel/meson-axg-cmcc-s1.dtb', dtb)
# AXG shares the PMU overflow line across the cluster. The upstream per-core
# IRQ map storms CPU0 when another core overflows. Use counting-only perf.
for prop in ('interrupts', 'interrupt-affinity'):
    subprocess.run(['fdtput', '-d', dtb, '/arm-pmu', prop], check=True)
# Reserve the shared ADC for SCP temperature sampling during the stress test.
if not args.audio_rootfs:
    for node in ('/keys', '/soc/bus@ff800000/adc@9000'):
        subprocess.run(['fdtput', '-t', 's', dtb, node, 'status', 'disabled'], check=True)
if args.bl301_top:
    # Cooling state zero denotes the highest OPP. Keep the stock 1000/500 MHz
    # trip targets when appending faster rates, including during fault tests.
    extra = len(bl301_profile(args.bl301_top)) - len(STOCK)
    for index, (low, high) in enumerate([(1, 2), (3, 0xffffffff)]):
        node = f'/thermal-zones/aml_thermal/cooling-maps/map{index}'
        cells = subprocess.check_output(['fdtget', '-t', 'u', dtb, node, 'cooling-device']).split()
        if list(map(int, cells[1:])) != [low, high]:
            parser.error('Unexpected S1 thermal cooling map')
        subprocess.run(['fdtput', '-t', 'u', dtb, node, 'cooling-device', cells[0],
                        str(low + extra), str(min(high + extra, 0xffffffff))], check=True)
archive = bytearray()


def entry(name, mode, data=b'', major=0, minor=0):
    name = name.encode() + b'\0'
    fields = (len(archive) + 1, mode, 0, 0, 1, 0, len(data), 0, 0, major, minor, len(name), 0)
    archive.extend(b'070701' + ''.join(f'{value:08x}' for value in fields).encode() + name)
    archive.extend(bytes(-len(archive) % 4))
    archive.extend(data)
    archive.extend(bytes(-len(archive) % 4))


entry('dev', 0o040755)
entry('dev/console', 0o020600, major=5, minor=1)
entry('init', 0o100755, (here / 'init').read_bytes())
if args.audio_rootfs:
    for directory in ['bin', 'lib', 'etc', 'etc/init.d', 'usr', 'usr/bin', 'usr/lib',
                      'usr/lib/alsa-lib', 'usr/share', 'usr/share/alsa', 'tmp', 'run']:
        entry(directory, 0o040755)
    entry('audio.sh', 0o100755, (board / 'dvfs/audio.sh').read_bytes())
entry('TRAILER!!!', 0)
archive.extend(bytes(-len(archive) % 512))
if args.audio_rootfs:
    files = ['bin/sh', 'bin/busybox', 'etc/group', 'etc/asound.conf', 'etc/init.d/S40cmcc-s1-audio',
             'lib/ld-linux-aarch64.so.1', 'lib/libc.so.6', 'lib/libm.so.6', 'lib/libresolv.so.2',
             'lib64', 'usr/lib64', 'usr/lib/libasound.so.2*',
             'usr/lib/alsa-lib/libasound_module_pcm_cmccusereq.so', 'usr/share/alsa/alsa.conf',
             'usr/bin/amixer', 'usr/bin/aplay', 'usr/bin/arecord']
    command = ['bsdtar', '-cf', '-', '--format', 'newc']
    for name in files:
        command.extend(['--include', name])
    archive.extend(subprocess.check_output([*command, '@' + str(args.audio_rootfs)]))
ramdisk = gzip.compress(archive, mtime=0)
(here / 'diag.cpio.gz').write_bytes(ramdisk)
cmdline = 'console=ttyAML0,115200 earlycon panic=5 rdinit=/init cpufreq.default_governor=powersave'
if args.mhu_cpu is not None:
    cmdline += f' s1_mhu_cpu={args.mhu_cpu}'
if args.thermal_test:
    cmdline += ' s1_thermal_test=1'
if args.bl301_top:
    cmdline += f' s1_bl301_top={args.bl301_top}'
pack(here / 'diag-ram.img', (here / 'kernel/Image.gz').read_bytes(), ramdisk,
     dtb.read_bytes(), cmdline,
     kernel_address=0x02000000, name=b'S1-DVFS-RAM')
digest = hashlib.sha256((here / 'diag-ram.img').read_bytes()).hexdigest()
(here / 'diag-ram.sha256').write_text(digest + '\n')
