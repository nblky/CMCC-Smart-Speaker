# SPDX-License-Identifier: GPL-2.0-only
"""Run the read-only board inventory against synthetic Linux files only."""
from pathlib import Path
import subprocess
import tempfile
import unittest


class HardwareTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.put('sys/firmware/devicetree/base/compatible', 'cmcc,cmcc-s1\0amlogic,meson-axg\0')
        self.put('proc/sys/kernel/osrelease', '7.3.10-cmcc-s1-trial')
        self.put('proc/cmdline', 'rdinit=/init console=ttyAML0,115200')
        self.put('proc/meminfo', 'MemTotal: 225596 kB\nMemAvailable: 48000 kB')
        self.put('proc/asound/card0/id', 'CMCCS1')
        self.put('fixture/media', '  ; type=INTEGER,access=rw---RW-,values=2,min=0,max=255,step=0\n  : values=0,0')
        self.put('fixture/mic', '  ; type=BOOLEAN,access=rw------,values=2\n  : values=off,off')
        self.put('run/cmcc-mic-muted', '')
        self.put('sys/devices/system/cpu/online', '0-3')
        self.put('sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq', '1200000')
        self.put('sys/devices/system/cpu/cpufreq/policy0/scaling_governor', 'schedutil')
        self.policy = 'sys/devices/system/cpu/cpufreq/policy0/'
        self.put(self.policy + 'scaling_driver', 'scpi-cpufreq')
        self.put(self.policy + 'related_cpus', '0 1 2 3')
        self.zone = 'sys/class/thermal/thermal_zone2/'
        self.put('sys/class/thermal/thermal_zone0/type', 'unrelated')
        for name, value in [('type', 'aml_thermal'), ('mode', 'enabled'), ('temp', '35000')]:
            self.put(self.zone + name, value)
        for n, kind in enumerate(('passive', 'passive', 'critical')):
            base = self.zone + f'trip_point_{n}_'
            self.put(base + 'type', kind)
            self.put(base + 'temp', str(70000 + n*10000))
            self.put(base + 'hyst', '5000')
        for index in (0, 1):
            self.put(self.zone + f'cdev{4-index}_trip_point', str(index))
            self.put(self.zone + f'cdev{4-index}/type', 'cpufreq-cpu0')
        self.put('sys/class/input/event2/device/name', 'keys')
        for idx in range(1, 37):
            self.put(f'sys/class/leds/ring:channel-{idx:02}/brightness', '0')
        for name in ('sound/pcmC0D0p', 'sound/pcmC0D1c', 'sound/pcmC0D5c', 'net/usb0', 'net/wlan0', 'bluetooth/hci0'):
            self.put('sys/class/' + name + '/private', 'do-not-print')
        for pid, name in enumerate(('cmcc-sserverd', 'cmcc-web', 'linux-voice-assistant-cpp', 'pulseaudio'), 1):
            self.process(pid, name)

    def process(self, pid, name):
        self.put(f'proc/{pid}/comm', name[:15])
        self.put(f'proc/{pid}/status', 'Threads: 1\nRssAnon: 256 kB\nVmHWM: 512 kB')
        self.put(f'proc/{pid}/smaps_rollup', 'Pss: 288 kB\nPss_Anon: 256 kB')
        (self.root / f'proc/{pid}/exe').symlink_to('/usr/bin/' + name)

    def put(self, path, text):
        path = self.root / path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text + '\n')

    def inspect(self, status):
        command = ['sh', Path(__file__).with_name('hardware.sh'), '--fixture', self.root]
        result = subprocess.run(command, capture_output=True, text=True)
        self.assertEqual(result.returncode, status, result.stdout + result.stderr)
        self.assertNotIn('do-not-print', result.stdout)
        return result.stdout

    def test_live_scpi_policy_and_cooling_links(self):
        self.assertIn('cpu_cooling=70,80 critical=90', self.inspect(0))
        for field, bad in [('mode', 'disabled'), ('temp', '4294967295'), ('temp', '90000'),
                           ('temp', 'n/a'), ('trip_point_1_hyst', '0'), ('trip_point_2_temp', '125000'),
                           ('cdev3_trip_point', '0'), ('cdev4/type', 'unrelated')]:
            path = self.root / self.zone / field
            good = path.read_bytes()
            with self.subTest(field=field, bad=bad):
                self.put(self.zone + field, bad)
                self.assertIn('CHECK scpi-thermal', self.inspect(1))
            path.write_bytes(good)
        self.put(self.policy + 'related_cpus', '0 1')
        self.put(self.policy + 'scaling_governor', 'performance')
        self.put(self.policy + 'scaling_cur_freq', '0')
        self.assertIn('failed_checks=3', self.inspect(1))

    def test_trial_checks_hardware_and_no_flash(self):
        self.assertIn('cmcc-kws muted count=0', self.inspect(0))
        self.put('proc/mtd', 'mtd0: 00100000 00020000 "boot"')
        self.assertIn('unexpected-storage', self.inspect(1))
        self.put('proc/sys/kernel/osrelease', '7.3.10-cmcc-s1-virt')
        self.inspect(2)

    def test_nand_and_broken_devices(self):
        self.put('proc/sys/kernel/osrelease', '7.3.10-cmcc-s1')
        self.put('proc/cmdline', 'root=ubi0:rootfs')
        self.put('proc/mounts', 'ubi1:data /run/cmcc-s1-data ubifs rw,noexec 0 0')
        self.put('run/cmcc-settings-ready', '')
        self.inspect(0)
        (self.root / 'sys/class/leds/ring:channel-36/brightness').unlink()
        (self.root / 'proc/4/exe').unlink()
        self.assertIn('failed_checks=2', self.inspect(1))
        self.put('sys/firmware/devicetree/base/compatible', 'some-other-board')
        self.inspect(2)

    def test_stereo_softvol_and_privacy_gate(self):
        self.assertIn('media_gain=0 mic_switch=off mic_gate=closed', self.inspect(0))
        self.put('fixture/mic', '  ; type=BOOLEAN,access=rw------,values=2\n  : values=on,on')
        self.assertIn('CHECK mixer-readback', self.inspect(1))
        (self.root / 'run/cmcc-mic-muted').unlink()
        self.assertIn('CHECK cmcc-kws-count=0', self.inspect(1))
        self.process(5, 'cmcc-kws')
        self.assertIn('mic_switch=on mic_gate=open', self.inspect(0))
        self.assertIn('cmcc-kws PssKiB=288', self.inspect(0))
        for values in ('1,0', '256,256', '1', 'bad'):
            self.put('fixture/media', f'  ; type=INTEGER,access=rw---RW-,values=2,min=0,max=255,step=0\n  : values={values}')
            self.assertIn('CHECK mixer-readback', self.inspect(1))
        (self.root / 'fixture/media').unlink()
        self.assertIn('CHECK mixer-readback', self.inspect(1))

    def test_resident_or_duplicate_wake_helper(self):
        self.process(5, 'cmcc-kws')
        self.assertIn('CHECK cmcc-kws-count=1', self.inspect(1))
        (self.root / 'run/cmcc-mic-muted').unlink()
        self.put('fixture/mic', '  ; type=BOOLEAN,access=rw------,values=2\n  : values=on,on')
        self.process(6, 'cmcc-kws')
        self.assertIn('CHECK cmcc-kws-count=2', self.inspect(1))


if __name__ == '__main__':
    unittest.main()
