"""Load only RAM on the CMCC-S1 test port. Capture filtered serial evidence."""
import argparse
from hashlib import sha256
from pathlib import Path
import re
import sys
import time

from analyze import BL301_TOPS, POWER_CODES, PROFILES, bl301_profile, check_stock, make_bl301, make_trial, trial_name


def checked(path, digest):
    data = path.read_bytes()
    if sha256(data).hexdigest() != digest:
        raise ValueError(f'Invalid SHA256 for {path.name}')
    return data


def wait_uart(s, marker, seconds, evidence=None):
    end = time.monotonic() + seconds
    pending = b''
    while time.monotonic() < end:
        pending += s.read(1)
        while b'\n' in pending:
            line, pending = pending.split(b'\n', 1)
            if evidence is not None and (line.startswith((b'DVFS PASS', b'DVFS PWM')) or b'S1-SCPI' in line):
                evidence.append(line.strip())
            if re.search(rb'DVFS|S1-SCPI|thermal|watchdog|BL2 USB|CPU clk|BL3x from|domain-0|Kernel panic|U-Boot 2015|'
                         rb'Starting kernel|Buildroot|failed|error|Restarting|InUsbBurn|usb flag|'
                         rb'Booting Android|Oops:|rsvmem|Ramdisk|Device Tree|ALSA|aplay|arecord|'
                         rb'amixer|audio.sh|S40cmcc|underrun|overrun|arm-pmu|nobody cared|Disabling IRQ', line, re.I):
                print(line.strip().decode(errors='replace'))
            if marker in line or (marker == b'watchdog armed 4s' and b'DVFS END' in line):
                return line.strip()
        if marker in pending and marker not in (b'DVFS RAM ONLY', b'DVFS END', b'watchdog armed 4s'):
            print(marker.decode())
            return
    raise TimeoutError(f'UART waiting for {marker!r}, tail {pending[-80:]!r}')


def shell(s, command, seconds=5):
    s.write(command + b'\r')
    end = time.monotonic() + seconds
    response = bytearray()
    while time.monotonic() < end:
        response.extend(s.read(s.in_waiting or 1))
        if response.endswith(b'# '):
            return bytes(response).replace(b'\r', b'').splitlines()[1:-1]
    raise TimeoutError(f'No shell prompt after {command!r}')


def radio_addresses(s):
    wifi = shell(s, b'cat /sys/class/net/wlan0/address')
    if wifi != [args.mac.encode()]:
        raise RuntimeError('Unexpected WLAN address')
    output = shell(s, b'bluetoothctl show | head -1')
    match = re.match(rb'Controller ((?:[0-9a-f]{2}:){5}[0-9a-f]{2})\b', b'\n'.join(output), re.I)
    if not match or match[1].lower() == wifi[0]:
        raise RuntimeError('Missing or duplicate Bluetooth address')
    return wifi[0] + b',' + match[1].lower()


def enter_uboot(s, image):
    s.write(b'\r')
    time.sleep(.5)
    prompt = s.read(s.in_waiting)
    if b'login:' in prompt:
        s.write(b'root\r')
        wait_uart(s, b'# ', 5)
    elif not prompt.rstrip().endswith(b'#'):
        raise RuntimeError('Linux serial prompt unavailable')
    if args.buildroot:
        # The Android v0 payload checksum excludes this command-line field.
        cmdline = image[64:576].rstrip(b'\0') + b' s1_ram_radio=' + radio_addresses(s)
        if len(cmdline) >= 512:
            raise ValueError('Boot arguments exceed the Android header')
        image = image[:64] + cmdline.ljust(512, b'\0') + image[576:]
    else:
        s.write(b'cat /sys/class/net/wlan0/address\r')
        wait_uart(s, args.mac.encode(), 4)
    s.write(b'sync\r')
    time.sleep(.5)
    s.write(b'reboot\r')
    wait_uart(s, b'stop autoboot', 40)
    s.write(b' ')
    wait_uart(s, b'axg_s420_v1#', 6)
    return image


def check_buildroot(s, image):
    wait_uart(s, b'CMCC-S1 Buildroot', 60)
    wait_uart(s, b' login:', 8)
    s.write(b'root\r')
    wait_uart(s, b'# ', 5)
    if b' s1_ram_radio=' + radio_addresses(s) not in image[64:576]:
        raise RuntimeError('Radio identity changed during RAM boot')
    if shell(s, b'ls -d /sys/class/mtd/mtd[0-9]* 2>/dev/null'):
        raise RuntimeError('Unexpected MTD device in RAM system')
    shell(s, b'cd /sys/devices/system/cpu/cpufreq/policy0')
    rates = [int(value) for value in b' '.join(shell(s, b'cat scaling_available_frequencies')).split()]
    if sorted(rates) != [mhz * 1000 for mhz, _ in bl301_profile(args.mhz)]:
        raise RuntimeError(f'Unexpected Buildroot clocks: {rates}')
    if shell(s, b'cat scaling_governor') != [b'schedutil']:
        raise RuntimeError('Expected schedutil governor')
    temp = int(shell(s, b'cat /sys/class/thermal/thermal_zone0/temp')[0])
    if not 0 < temp < 70000:
        raise RuntimeError(f'Unexpected initial temperature: {temp}')
    irqs = shell(s, b'grep platform_mhu_link /proc/interrupts')
    if len(irqs) != 2 or any(line.split()[2:5] != [b'0'] * 3 for line in irqs):
        raise RuntimeError(f'Unexpected mailbox delivery: {irqs}')
    shell(s, b'cd /')
    print('Buildroot RAM ready, schedutil kHz:', rates, 'temperature mC:', temp)
    for line in irqs:
        print(line.decode())


def connect(seconds):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        devices = list(usb.core.find(find_all=True, backend=backend, idVendor=0x1b8e, idProduct=0xc003))
        if len(devices) == 1 and (devices[0].bus, devices[0].port_numbers) == location:
            soc = pyamlboot.AmlogicSoC(usb_backend=backend)
            if (soc.dev.bus, soc.dev.port_numbers) != location:
                raise RuntimeError('unexpected USB port')
            try:
                soc.dev.get_active_configuration()
            except usb.core.USBError:
                soc.dev.set_configuration()
            print('USB stage', soc.identify().encode('latin1').hex())
            return soc
        time.sleep(.15)
    raise TimeoutError(f'Expected a single Amlogic USB target at {location}')


def bootrom(s, bl2, tpl):
    s.write(b'set_usb_boot 2\r')
    wait_uart(s, b'usb flag: 2', 3)
    time.sleep(.2)
    s.write(b'reboot cold_boot\r')
    wait_uart(s, b'Skip usb!', 10)
    soc = connect(15)
    ddr = 0xfffc0000
    params = 0xfffcc000
    soc.writeMemory(ddr, bl2)
    soc.writeLargeMemory(params, ddr_init, 32)
    soc.run(ddr)
    time.sleep(1)
    stage = soc.identify().encode('latin1')
    print('DDR stage', stage.hex())
    if stage[3] == 8:
        soc.run(params)
        time.sleep(1)
    soc.writeLargeMemory(ddr, bl2, 64)
    soc.writeLargeMemory(params, run_fip, 48)
    soc.writeLargeMemory(0x0200c000, tpl, 64)
    soc.run(params if stage[3] == 8 else ddr)
    soc.disposeDevice()
    wait_uart(s, b'Load BL3x from USB', 12)
    wait_uart(s, b'InUsbBurn', 12)


def transfer(soc, address, payload):
    payload += bytes(-len(payload) % 512)
    for start in range(0, len(payload), 65536):
        block = payload[start:start + 65536]
        for attempt in range(3):
            soc.writeLargeMemory(address + start, block, 512)
            # The AXG USB loader may leave data pending after a bulk IN timeout.
            # Use the control endpoint for readback, keeping bulk OUT for writes.
            readback = b''.join(
                bytes(soc.readSimpleMemory(address + start + offset, 64))
                for offset in range(0, len(block), 64)
            )
            if readback == block:
                break
            time.sleep(.2)
        else:
            raise RuntimeError(f'RAM verification failed at {address + start:#x}')
    print('RAM verified', hex(address), len(payload))


def ram_command(soc, s, command):
    soc.tplCommand(1, command)
    deadline = time.monotonic() + 4
    reply = b''
    while time.monotonic() < deadline:
        line = s.readline()
        reply += line
        if b'[info]success' in line:
            print('USB RAM command OK:', command)
            time.sleep(.05)
            return reply
        if b'[info]failed' in line or b'Synchronous Abort' in line:
            break
    raise RuntimeError(f'{command}: {reply[-500:]!r}')


def upload(s, image, dtb, early):
    soc = connect(12)
    address = 0x06000000
    if soc.identify().encode('latin1')[:4] != bytes.fromhex('00070010'):
        raise RuntimeError('Expected S1 U-Boot USB stage')
    for attempt in range(8):
        time.sleep(.15)
        soc.writeMemory(address, image[:64])
        if bytes(soc.readSimpleMemory(address, 64)) == image[:64]:
            break
    else:
        raise RuntimeError('RAM transport failed')
    transfer(soc, 0x01000000, dtb)
    transfer(soc, address, image)
    if early:
        # Factory USB entry runs in board_init, before initr_env. Import the
        # compiled environment into RAM so bootm can set its working FDT.
        ram_command(soc, s, 'env default -a')
        ram_command(soc, s, 'fdt addr 1000000')
        reply = ram_command(soc, s, 'printenv fdtaddr')
        if not re.search(rb'fdtaddr=(?:0x)?0*1000000\s', reply):
            raise RuntimeError(f'Unexpected working FDT: {reply!r}')
        ram_command(soc, s, 'rsvmem check')
    try:
        soc.tplCommand(1, 'bootm 06000000')
    except usb.core.USBError as error:
        print('USB bootm:', error)
    finally:
        soc.disposeDevice()
    if args.buildroot:
        check_buildroot(s, image)
        return
    expected = 1200 if args.action == 'baseline' else args.mhz
    evidence = []
    banner = wait_uart(s, b'DVFS RAM ONLY', 25)
    thermal = b's1_thermal_test=1' in image[64:576]
    result = wait_uart(s, b'watchdog armed 4s' if thermal else b'DVFS END', 25, evidence)
    start = time.monotonic()
    wait_uart(s, b'Load BL3x from NAND', 20)
    reset_time = time.monotonic() - start
    wait_uart(s, b' login:', 45)
    if f'max_khz={expected}000 '.encode() not in banner:
        raise RuntimeError(f'Unexpected maximum clock: {banner!r}')
    if thermal:
        if b'DVFS thermal PASS watchdog armed 4s' not in result:
            raise RuntimeError(f'Thermal diagnostic halted: {result!r}')
        if not 3.5 <= reset_time <= 7:
            raise RuntimeError(f'Unexpected watchdog reset timing: {reset_time:.2f}s')
        print(f'Watchdog reset to NAND in {reset_time:.2f}s')
        return
    if b'DVFS END OK final_khz=100000 errors=0' not in result:
        raise RuntimeError(f'Diagnostic halted: {result!r}')
    for line in evidence:
        if b'S1-SCPI' in line and b'stage=firmware ret=0 ' not in line:
            raise RuntimeError(f'SCPI communication failed during the trial: {line!r}')
    stages = [1200]
    if expected > 1200:
        if args.bl301:
            stages.extend(mhz for mhz in BL301_TOPS if 1200 < mhz < expected)
        stages.extend([expected, 1200])
    passed = [int(line.split()[2]) for line in evidence if line.startswith(b'DVFS PASS')]
    if passed != [mhz * 1000 for mhz in stages]:
        raise RuntimeError('Incomplete diagnostic log')
    expected_pwm = []
    for mhz in [100, *stages]:
        code = {100: 0x0e000e, 1200: POWER_CODES[1050]}.get(mhz, POWER_CODES[args.mv])
        expected_pwm.append(f'DVFS PWM khz={mhz}000 B={code:08x} D={code:08x}'.encode())
    if [line for line in evidence if line.startswith(b'DVFS PWM')] != expected_pwm:
        raise RuntimeError('Measured PWM codes differ from the selected profile')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['baseline', 'trial', 'check'])
    parser.add_argument('--mhz', type=int, default=1296, choices=[1200, *PROFILES])
    parser.add_argument('--bl301', action='store_true', help='Load the matched compiled BL301 RAM profile')
    parser.add_argument('--buildroot', action='store_true', help='Boot the full RAM system and leave it running')
    parser.add_argument('--mv', type=int, default=1050, choices=POWER_CODES)
    parser.add_argument('--stock-dir', type=Path, required=True)
    parser.add_argument('--hostlib', type=Path, required=True, help='AXG BL2 parameters and Python USB modules')
    parser.add_argument('--output', type=Path, default=Path('out/cmcc-s1/dvfs-ram'))
    parser.add_argument('--port', help='UART device, 115200 8N1')
    parser.add_argument('--mac', type=str.lower, help='expected wlan0 MAC address')
    parser.add_argument('--usb', help='USB bus and physical path, e.g. 2:1.2')
    args = parser.parse_args()
    if args.buildroot and not args.bl301:
        parser.error('Buildroot requires --bl301')
    out = args.output
    bl2 = checked(args.stock_dir / 'u-boot.bin.usb.bl2', '251c0f9b0212c5acc07b7d2700dc14ed0e6a6a3e910cce491cb065f96dfc0bf1')
    ddr_init = checked(args.hostlib / 'usbbl2runpara_ddrinit.bin', '683421dc5900f8b6b10105f2a6d541fa35eab1d58555b7478ebadbec0948e850')
    run_fip = checked(args.hostlib / 'usbbl2runpara_runfipimg.bin', '39996bded3c2977384ae21cba323b4849d4b223f5ae0b2b3176d8e0c71198da1')
    stock = (args.stock_dir / 'u-boot.bin.usb.tpl').read_bytes()
    if args.action == 'baseline':
        if args.bl301:
            parser.error('Baseline uses the original bootloader')
        check_stock(stock)
        tpl = stock
    else:
        if args.bl301:
            if args.mv != 1050 or args.mhz not in BL301_TOPS:
                parser.error('Invalid BL301 profile')
            tpl = make_bl301(stock, args.mhz, (out / 'bl301/dvfs.bin').read_bytes())
        else:
            tpl = make_trial(stock, args.mhz, args.mv)
        checked(out / trial_name(args.mhz, args.mv, args.bl301), sha256(tpl).hexdigest())
    stem, name = ('buildroot', b'S1-BUILDROOT') if args.buildroot else ('diag', b'S1-DVFS-RAM')
    image = checked(out / f'{stem}-ram.img', (out / f'{stem}-ram.sha256').read_text().strip())
    dtb = (out / f'{stem}.dtb').read_bytes()
    if not 0 < len(image) <= 0x3000000 or not image.startswith(b'ANDROID!') or image[48:64].rstrip(b'\0') != name:
        parser.error('Invalid diagnostic image')
    if not 0 < len(dtb) <= 0x40000 or b'cmcc,cmcc-s1\0' not in dtb or dtb not in image:
        parser.error('Expected the S1 device tree embedded in the diagnostic image')
    tops = re.findall(rb'\bs1_bl301_top=(\d+)\b', image[64:576])
    if tops != ([str(args.mhz).encode()] if args.bl301 else []):
        parser.error('BL301 and diagnostic cooling profiles differ')
    if args.action == 'check':
        print('Inputs verified', len(bl2), len(tpl), len(image), len(dtb))
        sys.exit(0)
    if args.action != 'baseline' and not args.bl301 and b's1_thermal_test=1' in image[64:576]:
        parser.error('Thermal tests require the stock baseline or matched BL301 cooling maps')
    if not args.port or not re.fullmatch(r'(?:[0-9a-f]{2}:){5}[0-9a-f]{2}', args.mac or ''):
        parser.error('Provide --port and --mac for a hardware run')
    if not re.fullmatch(r'\d+:\d+(?:\.\d+)*', args.usb or ''):
        parser.error('Provide --usb BUS:PORT[.PORT...] for a hardware run')
    bus, ports = args.usb.split(':')
    location = (int(bus), tuple(map(int, ports.split('.'))))
    sys.path.insert(0, str(args.hostlib))
    import serial
    import pyamlboot
    import usb.backend.libusb1
    import usb.core
    import usb.util

    backend = usb.backend.libusb1.get_backend()
    if backend is None and sys.platform == 'darwin':
        backend = usb.backend.libusb1.get_backend(find_library=lambda _: '/opt/homebrew/lib/libusb-1.0.dylib')
    if backend is None:
        parser.error('Missing libusb-1.0 backend')
    linux_device = usb.core.find(backend=backend, idVendor=0x1d6b,
                                 custom_match=lambda dev: dev.idProduct in (0x0104, 0x0105) and
                                 (dev.bus, dev.port_numbers) == location)
    if linux_device is None:
        parser.error(f'No S1 Linux USB gadget at {args.usb}')
    usb.util.dispose_resources(linux_device)
    if usb.core.find(backend=backend, idVendor=0x1b8e, idProduct=0xc003) is not None:
        parser.error('Another Amlogic USB boot session is active')
    with serial.Serial(args.port, 115200, timeout=.1, exclusive=True) as s:
        image = enter_uboot(s, image)
        if args.action == 'baseline':
            s.write(b'update 30000 30000\r')
            wait_uart(s, b'InUsbBurn', 8)
        else:
            bootrom(s, bl2, tpl)
        upload(s, image, dtb, early=args.action == 'trial')
