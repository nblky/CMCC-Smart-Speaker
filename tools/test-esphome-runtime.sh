#!/bin/bash
# Inside the isolated test container only; stdout carries the Native API stream.
set -eu
. /board.env
root=/build/$1/target
mkdir -p /run/cmcc-ha /run/cmcc-ha-data /data/conf "$(dirname "$CMCC_RELEASE_FILE")"
printf '%s\n' test-2026.12 > "$CMCC_RELEASE_FILE"
printf '%s\n' 'pcm.cmcc_array { type null }' >/tmp/asound.conf
export ALSA_CONFIG_PATH=/tmp/asound.conf CMCC_WIFI_MAC=02:00:00:00:00:13
# ALSA null otherwise captures as fast as the CPU allows, overflowing the
# helper socket and starving the API. Pace reads in this test process only.
gcc -shared -fPIC -O2 -DCHANNELS="$CMCC_CAPTURE_CHANNELS" -x c - -ldl -lm -o /tmp/pace.so <<'C'
#define _GNU_SOURCE
#include <dlfcn.h>
#include <unistd.h>
#include <math.h>
#include <string.h>
long snd_pcm_readi(void *p, void *data, unsigned long n) {
    static long (*readi)(void *,void *,unsigned long);
    if (!readi) readi=dlsym(RTLD_NEXT,"snd_pcm_readi");
    usleep(n*1000000UL/16000);
    long got=readi(p,data,n);
    if (got<=0) return got;
    memset(data,0,got*CHANNELS*2);
    static unsigned t;
    if (access("/tmp/tone",F_OK)==0) {
        for (long i=0;i<got;i++,t++) {
            const double phase=2*M_PI*150*t/16000;
            short x=2500*sin(phase)+900*sin(3*phase);
            for (int ch=0;ch<CHANNELS-2;ch++) ((short*)data)[i*CHANNELS+ch]=x;
        }
    }
    return got;
}
C
ln -s "$root/usr/share/thirdreality" /usr/share/thirdreality
touch /run/cmcc-ha-wake-chime-off
printf '%s\n' '{"active_wake_words":["old-model","legacy"]}' >/data/conf/preferences.json
mkdir -p /opt/cmcc-factory-wake
# Test-only protocol stub. No acoustic detection is performed.
printf '%s\n' '#!/usr/bin/python3' 'import socket, os' 's=socket.socket(fileno=0)' \
    'while s.recv(8192):' '    try: os.unlink("/tmp/detect")' '    except FileNotFoundError: continue' \
    '    s.send(b"W")' >/opt/cmcc-factory-wake/run
chmod 755 /opt/cmcc-factory-wake/run
if [ -x /household.test ]; then
    CMCC_TEST_HOUSEHOLD=1 /household.test -test.run '^TestHouseholdFixture$' >&2 &
    for i in $(seq 1 50); do
        if [ -S /run/cmcc-household.sock ]; then break; fi
        sleep .05
    done
    test -S /run/cmcc-household.sock
fi
python3 -c '
import wave
with wave.open("/tmp/test.wav", "wb") as wav:
    wav.setparams((1, 2, 16000, 0, "NONE", "NONE"))
    wav.writeframes(bytes(16000 * 2 * 30))
with wave.open("/tmp/brief.wav", "wb") as wav:
    wav.setparams((1, 2, 16000, 0, "NONE", "NONE"))
    wav.writeframes(bytes(9600))
'
if [ "$1" = cmcc-s1 ]; then
    mkdir -p /run/wpa_supplicant
    python3 -c '
import socket
s = socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM)
s.bind("/run/wpa_supplicant/wlan0")
while True:
    data, addr = s.recvfrom(1024)
    assert data == b"STATUS"
    s.sendto(b"ssid=\\xe5\\xae\\xb6 5G\nwpa_state=COMPLETED\nip_address=192.0.2.5\n", addr)
' &
    for i in $(seq 1 50); do
        if [ -S /run/wpa_supplicant/wlan0 ]; then break; fi
        sleep .05
    done
fi
"$root/lib/ld-linux-aarch64.so.1" --preload /tmp/pace.so --library-path "$root/lib:$root/usr/lib:$root/usr/lib/pulseaudio" /voice \
    --name CMCC-Test-0013 --port 16053 --preferences-file /data/conf/preferences.json \
    --audio-device null --capture-alsa-device cmcc_array --capture-channels "$CMCC_CAPTURE_CHANNELS" \
    --capture-ref-channels "$CMCC_REF_CHANNELS" --voice-backend ha --wakeword-models old-model \
    >/tmp/voice.log 2>&1 &
pid=$!
cleanup_voice() {
    if ! kill "$pid" 2>/dev/null; then
        # The temporary container disappears on exit. Preserve crash details
        # on stderr; stdout is the binary ESPHome API stream.
        wait "$pid" || printf 'Voice process exited with status %s\n' "$?" >&2
        tail -n 80 /tmp/voice.log >&2
    fi
}
trap cleanup_voice EXIT
# Empty/missing integration preferences must not bind either listener. Exercise
# the same local control socket the Web UI uses, then check persistence.
python3 - <<'CHECK'
import json, socket, time, os

def listening(port):
    for filename in ('/proc/net/tcp','/proc/net/tcp6'):
        if not os.path.exists(filename): continue
        with open(filename) as f:
            for line in list(f)[1:]:
                cols = line.split()
                if cols[3] == '0A' and int(cols[1].split(':')[1],16) == port: return True
    return False

def wait(check, message):
    for _ in range(120):
        if check(): return
        time.sleep(.05)
    raise RuntimeError(message)

wait(lambda: os.path.exists('/tmp/lva-control.sock'), 'missing control socket')
time.sleep(.35)
assert not listening(16053) and not listening(8928), 'integration enabled by default'
s=socket.socket(socket.AF_UNIX,socket.SOCK_DGRAM)
s.bind('/tmp/integration-test.sock')
s.settimeout(5)
for service,port,value in [('ESPHOME',16053,1),('SENDSPIN',8928,1),('SENDSPIN',8928,0),('ESPHOME',16053,0),('ESPHOME',16053,1)]:
    s.sendto(f'CMCC_{service}:{value}'.encode(),'/tmp/lva-control.sock')
    assert s.recv(64)==b'OK', service
    wait(lambda: listening(port)==bool(value), f'{service} listener did not reach {value}')
    wait(lambda: json.load(open('/data/conf/preferences.json')).get(service.lower()+'_enabled')==value, f'{service} setting not persisted')
CHECK
python3 -c '
import os, select, socket, sys, time
for _ in range(150):
    try:
        sock = socket.create_connection(("127.0.0.1", 16053))
        break
    except OSError:
        time.sleep(.05)
else:
    sys.exit("Native API did not start")
while True:
    readable, _, _ = select.select([0, sock], [], [], 30)
    if not readable:
        sys.exit("Native API test timed out")
    for fd in readable:
        data = os.read(0, 65536) if fd == 0 else sock.recv(65536)
        if not data:
            sys.exit(0)
        if fd == 0:
            sock.sendall(data)
        else:
            sys.stdout.buffer.write(data)
            sys.stdout.buffer.flush()
'
