# SPDX-License-Identifier: GPL-2.0-only
"""Exercise the installed S1 receiver on an isolated, adapter-free D-Bus."""
from contextlib import contextmanager
from pathlib import Path
import os
import re
import shlex
import subprocess
import tempfile
import time


def check_receiver(root):
    assert (root / 'usr/share/licenses/fdk-aac/NOTICE').stat().st_size > 1000
    assert not list((root / 'usr/lib').glob('lib*aptx.so*')), 'stale Bluetooth codec library'
    assert b'aptx' not in subprocess.check_output(['readelf', '-d', root/'usr/bin/bluealsa']).lower()

    # --help lists compiled codecs, including endpoints disabled at startup.
    # Read the real S1 init arguments, then verify the daemon's manager state.
    script = (root / 'etc/init.d/S52cmcc-bluetooth-audio').read_text()
    wifi = (root / 'etc/init.d/S49cmcc-web').read_text()
    guard = r'if \[ -f /etc/cmcc-s1-rust-mixer \]; then\n(.*?)\n +fi\b'
    assert (root / 'usr/sbin/iw').is_file()
    assert 'iw dev wlan0 set power_save off' in re.search(guard, wifi, re.S)[1]
    assert 'wifi-start)' in wifi
    receiver = re.search(guard, script, re.S)[1]
    for program, option in [('bluealsa', 'CMCC_S1_BT_RETRY'), ('bluealsa-aplay', 'CMCC_S1_BT_ADAPTIVE')]:
        assert f'export {option}=1' in receiver, option
        assert option.encode() in (root / 'usr/bin' / program).read_bytes(), program
    assert '-x /usr/bin/bluealsa-aplay ' in script and '--profile-a2dp' in script
    assert '--pcm-buffer-time=80000 --pcm-period-time=10000' in script
    print('S1 Wi-Fi power policy, A2DP retry and adaptive player installed')
    base, extra = re.findall(r'^\s*set -- (.*)$', script, re.M)
    assert extra.startswith('"$@" ') and 'bluealsa.log" -- "$@"' in script
    args = shlex.split(base) + shlex.split(extra)[1:]
    with tempfile.TemporaryDirectory() as tmp:
        socket = Path(tmp) / 'bus'
        address = f'unix:path={socket}'
        config = Path(tmp) / 'bus.conf'
        config.write_text(f"""<busconfig><type>system</type><listen>{address}</listen>
          <policy context="default"><allow send_destination="*"/><allow receive_sender="*"/>
          <allow own="*"/><allow user="*"/></policy></busconfig>""")
        env = dict(os.environ, DBUS_SYSTEM_BUS_ADDRESS=address)

        def cmd(name, *flags):
            return [root/'lib/ld-linux-aarch64.so.1', '--library-path',
                    f'{root}/lib:{root}/usr/lib', root/'usr/bin'/name, *flags]

        @contextmanager
        def service(*args):
            with subprocess.Popen(cmd(*args), env=env, stderr=subprocess.DEVNULL) as proc:
                try:
                    yield proc
                finally:
                    proc.terminate()

        with service('dbus-daemon', '--nofork', f'--config-file={config}') as bus:
            for _ in range(50):
                if socket.exists() or bus.poll() is not None:
                    break
                time.sleep(.04)
            assert socket.exists(), 'test D-Bus unavailable'
            with service('bluealsa', *args) as daemon:
                for _ in range(50):
                    assert daemon.poll() is None, 'BlueALSA exited during receiver initialization'
                    result = subprocess.run(cmd('bluealsa-cli', 'status'), env=env, timeout=3,
                                            capture_output=True, text=True)
                    if result.returncode == 0:
                        break
                    time.sleep(.04)
                sink = re.search(r'^\s*A2DP-sink\s*:\s*(.+)$', result.stdout, re.M)
                assert sink and set(sink[1].split()) == {'SBC', 'AAC'}, result.stdout
                print('S1 BlueALSA enabled A2DP sink codecs (private bus, no phone)', sink[1])
