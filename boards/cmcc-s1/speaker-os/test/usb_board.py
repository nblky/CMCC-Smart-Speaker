#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Read a narrow S1 NAND hardware baseline using the existing USB dashboard."""
from datetime import datetime, timezone
import http.client
import json
import re
import sys
import time

from measure import identity
from nand_health import volumes
from usb import USB_ADDRESS, check, read_status


def dashboard(conn, action):
    # Both dashboard queries use POST. Do not accept paths or bodies from the CLI.
    body = {'diag': b'{"name":"log"}', 'telemetry': b'{}'}[action]
    conn.request('POST', '/api/' + action, body, {'Content-Type': 'application/json', 'X-CMCC-Request': '1'})
    response = conn.getresponse()
    check(response.status == 200, f'{action} HTTP {response.status}')
    raw = response.read(131073)
    check(len(raw) <= 131072, 'oversize dashboard response')
    return json.loads(raw)


def extract(log, stats):
    # Never return a raw line, PID, UUID, network address, credential or sensor label.
    check(isinstance(log, str) and 'SMP: Total of 4 processors activated' in log and
          'Amlogic Meson AXG' in log and 'nand: 256 MiB' in log, 'S1 boot log unavailable or truncated')
    opp = re.findall(r'S1 thermal: CPU limits by frequency, (\d+) OPPs', log)
    check(len(opp) == 1 and 1 < int(opp[0]) <= 32, 'missing S1 cooling table')
    ram = re.findall(r'Memory: \d+K/262144K available \([^\n)]*?, (\d+)K reserved, (\d+)K cma-reserved\)', log)
    check(len(ram) == 1 and 0 < int(ram[0][0]) < 262144, 'missing boot memory geometry')
    cpu, mem = stats['cpu'], stats['mem']
    temps = [row['c'] for row in stats['temps'] if row.get('name') == 'aml_thermal']
    check(len(temps) == 1 and type(temps[0]) in (float, int) and -40 <= temps[0] < 125, 'invalid S1 thermal sensor')
    rates = cpu['freq_khz']
    check(isinstance(rates, list) and len(rates) == 4 and cpu['governor'] == 'schedutil' and
          all(type(value) is int and 0 < value <= 2000000 for value in [*rates, cpu['hardware_max_khz'],
              cpu['max_khz'], cpu['rate_limit_us']]) and max(rates) <= cpu['hardware_max_khz'] and
          cpu['max_khz'] <= cpu['hardware_max_khz'], 'invalid CPU policy')
    check(all(type(mem[k]) is int for k in ('available_kb', 'total_kb')) and
          0 < mem['available_kb'] <= mem['total_kb'] <= 262144, 'invalid S1 memory sample')
    return dict(volumes=volumes(log), oppCount=int(opp[0]), bootReservedKiB=int(ram[0][0]),
                cmaReservedKiB=int(ram[0][1]), availableKiB=mem['available_kb'], totalKiB=mem['total_kb'],
                thermalC=temps[0], freqKHz=rates, governor='schedutil', hardwareMaxKHz=cpu['hardware_max_khz'],
                policyMaxKHz=cpu['max_khz'], rateLimitUs=cpu['rate_limit_us'],
                bootMarkers={key: token in log for key, token in [('usb', 'dwc2 '), ('sdioWifi', 'rtw88_8723ds'),
                                                                   ('uartBluetooth', 'rtl8723ds')]})


def capture():
    start = time.monotonic()
    device, uptime = identity()
    check(device['bootMode'] == 'nand' and read_status('security')['usb'] is True, 'expected direct USB and NAND boot')
    check(re.fullmatch(r'[a-zA-Z0-9.+_-]{1,96}', device['version']) and
          re.fullmatch(r'7\.3\.\d+(?:-cmcc-s1)?', device['kernel']), 'unexpected S1 release')
    conn = http.client.HTTPConnection(USB_ADDRESS, timeout=5)
    try:
        data = extract(dashboard(conn, 'diag'), dashboard(conn, 'telemetry'))
    finally:
        conn.close()
    after, end = identity()
    check(device == after and 0 <= end - uptime <= time.monotonic() - start + 2, 'reboot during sample')
    return dict(checkedAt=datetime.now(timezone.utc).isoformat(timespec='seconds'), board=device, **data)


if __name__ == '__main__':
    try:
        print(json.dumps(capture(), indent=2))
    except (ValueError, TypeError, KeyError, IndexError, AttributeError, OSError, http.client.HTTPException) as error:
        sys.exit(f'S1 USB hardware check failed: {error}')
