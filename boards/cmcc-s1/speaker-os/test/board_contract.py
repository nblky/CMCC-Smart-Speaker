# SPDX-License-Identifier: GPL-2.0-only
"""Check the connections in the compiled S1 DTB, including phandle targets."""
from pathlib import Path
import struct
import subprocess


def read_properties(dtb, keys):
    # fdtget returns one hexadecimal byte array per property. Preserve empty
    # properties and string-list boundaries such as the ASoC routing pairs.
    args = [item for key in keys for item in key]
    result = subprocess.run(['fdtget', '-t', 'bx', dtb, *args], text=True, capture_output=True)
    lines = result.stdout.splitlines()
    if result.returncode or len(lines) != len(keys):
        key = keys[len(lines)] if len(lines) < len(keys) else dtb
        raise ValueError(f'{key} missing or unreadable in {dtb}: {result.stderr.strip()}')
    return {key: bytes(int(item, 16) for item in line.split()) for key, line in zip(keys, lines)}


def cells(*values):
    return struct.pack(f'>{len(values)}I', *values)


def strings(*values):
    return b''.join(value.encode() + b'\0' for value in values)


def verify_board(dtb: Path, *, dual_radio=False):
    adc = '/soc/bus@ff800000/adc@9000'
    led_bus = '/soc/bus@ff800000/i2c@5000'
    ring = led_bus + '/led-controller@3c'
    amp_bus = '/soc/bus@ffd00000/i2c@1e000'
    amplifier = amp_bus + '/audio-codec@2a'
    bt_uart = '/soc/bus@ffd00000/serial@24000'
    sdio = '/soc/bus@ffe00000/mmc@5000'
    audio = '/soc/bus@ff642000/audio-controller@'
    pdm = '/soc/audio-controller@ff632000'
    zone = '/thermal-zones/aml_thermal'
    pins = '/soc/bus@ff634000/pinctrl@480/'
    ao = '/soc/bus@ff800000/pinctrl@14/'
    gpio = pins + 'bank@480'
    clkc = '/soc/bus@ff63c000/system-controller@0/clock-controller'
    aclk = '/soc/bus@ff642000/clock-controller@0'
    pwm = '/soc/bus@ffd00000/pwm@1b000'
    uart = '/soc/bus@ff800000/serial@3000'
    phy = '/soc/bus@ffe00000/phy@9020'
    usb = '/soc/usb@ffe09080'
    mailbox = '/soc/mailbox@ff63c404'
    sram = '/soc/sram@fffc0000/scp-sram@'
    pin_groups = {
        pdm: [pins + name for name in ('pdm_dclk_a14', 'pdm_din0', 'pdm_din1', 'pdm_din2', 'pdm_din3')],
        '/audio-controller-2': [pins + name for name in ('tdmc_sclk', 'tdmc_fs', 'tdmc_dout0')],
        amp_bus: [pins+'i2c1_z'], led_bus: [ao+'i2c_ao_sck_10', ao+'i2c_ao_sda_11'],
        bt_uart: [pins+'uart_a', pins+'uart_a_cts_rts'], uart: [ao+'uart_ao_a'],
        sdio: [pins+'sdio'], pwm: [pins+'pwm_a_x20'],
    }
    # Resolve provider references by path. Phandle numbers may change on
    # every recompile, even with identical hardware wiring.
    links = [audio + '1c0', audio + '100', '/audio-controller-2', pdm, audio + '140']
    providers = [*links, audio+'580', audio+'3c0', adc, amplifier, '/microphone-codec',
                 '/scpi/sensors', '/scpi/clocks/clocks-0', '/cpus/cpu@0',
                 zone+'/trips/warm', zone+'/trips/high', '/sdio-pwrseq', '/wifi32k',
                 gpio, clkc, aclk, pwm, phy, mailbox, sram+'13000', sram+'13400',
                 '/regulator-wifi', '/regulator-vddio-ao18', pins+'sdio_clk_gate',
                 *(pin for group in pin_groups.values() for pin in group)]
    phandles = read_properties(dtb, [(path, 'phandle') for path in providers])
    ids = {path: value for (path, _), value in phandles.items()}
    if len(set(ids.values())) != len(ids) or any(len(v) != 4 or v in (cells(0), cells(0xffffffff)) for v in ids.values()):
        raise ValueError('invalid or duplicate S1 provider phandle')
    expected = {
        ('/memory@0', 'reg'): cells(0, 0, 0, 256 << 20),
        ('/reserved-memory/hwrom@0', 'reg'): cells(0, 0, 0, 16 << 20),
        ('/reserved-memory/hwrom@0', 'no-map'): b'',
        ('/reserved-memory/secmon@5000000', 'reg'): cells(0, 80 << 20, 0, 3 << 20),
        ('/reserved-memory/secmon@5000000', 'no-map'): b'',
        (zone, 'thermal-sensors'): ids['/scpi/sensors'] + cells(0),
        (zone, 'polling-delay'): cells(1000), (zone, 'polling-delay-passive'): cells(250),
        ('/scpi', 'mboxes'): ids[mailbox] + cells(1) + ids[mailbox] + cells(2),
        ('/scpi', 'shmem'): ids[sram+'13000'] + ids[sram+'13400'],
        ('/saradc', 'reg'): cells(0, 0xff809000, 0, 0x38),
        (adc, 'vref-supply'): ids['/regulator-vddio-ao18'],
        ('/keys', 'io-channels'): ids[adc] + cells(0),
        ('/keys', 'keyup-threshold-microvolt'): cells(1800000),
        ('/keys', 'poll-interval'): cells(30),
        ('/keys', 'cmcc,press-tolerance-microvolt'): cells(35000),
        (ring, 'reg'): cells(0x3c),
        (amplifier, 'reg'): cells(0x2a),
        (amplifier, 'reset-gpios'): ids[gpio] + cells(6, 1),
        (amp_bus, 'clock-frequency'): cells(100000),
        (clkc, 'compatible'): strings('amlogic,axg-clkc'),
        (aclk, 'compatible'): strings('amlogic,axg-audio-clkc'),
        (pdm, 'clocks'): b''.join(ids[aclk] + cells(clk) for clk in (30, 57, 58)),
        ('/audio-controller-2', 'clocks'): b''.join(ids[aclk] + cells(clk) for clk in (81, 88, 51)),
        ('/sound', 'assigned-clock-rates'): cells(589824000, 270950400, 393216000),
        ('/sound', 'model'): strings('CMCC-S1'),
        ('/sound', 'audio-aux-devs'): ids[audio+'580'] + ids[audio+'3c0'],
        ('/sound', 'audio-routing'): strings('TDMOUT_C IN 0', 'FRDDR_A OUT 2', 'TDM_C Playback', 'TDMOUT_C OUT',
                                           'TODDR_A IN 4', 'PDM Capture', 'TDMIN_LB IN 2', 'TDM_C Loopback',
                                           'TODDR_B IN 6', 'TDMIN_LB OUT', 'Speaker', 'OUT'),
        ('/sound/dai-link-2/codec', 'sound-dai'): ids[amplifier],
        ('/sound/dai-link-2', 'dai-tdm-slot-num'): cells(2),
        ('/sound/dai-link-2', 'dai-tdm-slot-width'): cells(32),
        ('/sound/dai-link-2', 'dai-format'): strings('i2s'),
        ('/sound/dai-link-2', 'dai-tdm-slot-tx-mask-0'): cells(1, 1),
        ('/sound/dai-link-2', 'continuous-clock'): b'', ('/sound/dai-link-2', 'mclk-fs'): cells(256),
        ('/sound/dai-link-3/codec', 'sound-dai'): ids['/microphone-codec'],
        ('/microphone-codec', 'num-channels'): cells(8),
        (bt_uart, 'uart-has-rtscts'): b'',
        (bt_uart+'/bluetooth', 'compatible'): strings('realtek,rtl8723ds-bt'),
        (bt_uart+'/bluetooth', 'enable-gpios'): ids[gpio] + cells(68, 0),
        (sdio, 'vmmc-supply'): ids['/regulator-wifi'],
        (sdio, 'pinctrl-1'): ids[pins+'sdio_clk_gate'], (sdio, 'non-removable'): b'',
        (sdio, 'max-frequency'): cells(25000000),
        (sdio, 'bus-width'): cells(4), (sdio, 'cap-sdio-irq'): b'',
        (sdio, 'mmc-pwrseq'): ids['/sdio-pwrseq'],
        ('/sdio-pwrseq', 'clocks'): ids['/wifi32k'], ('/wifi32k', 'clock-frequency'): cells(32768),
        ('/sdio-pwrseq', 'reset-gpios'): ids[gpio] + cells(54, 1),
        ('/sdio-pwrseq', 'post-power-on-delay-ms'): cells(200),
        ('/wifi32k', 'pwms'): ids[pwm] + cells(0, 30518, 0),
        (phy, 'compatible'): strings('amlogic,meson-gxl-usb2-phy'),
        (usb, 'compatible'): strings('amlogic,meson-axg-usb-ctrl'), (usb, 'phys'): ids[phy],
        (usb+'/usb@ff400000', 'phys'): ids[phy], (usb+'/usb@ff400000', 'dr_mode'): strings('peripheral'),
    }
    for path, group in pin_groups.items():
        expected[path, 'pinctrl-0'] = b''.join(ids[pin] for pin in group)
    for pin in (*pin_groups[pdm], *pin_groups['/audio-controller-2']):
        expected[pin+'/mux', 'groups'] = strings(pin.split('/')[-1])
        expected[pin+'/mux', 'function'] = strings('pdm' if pin.startswith(pins+'pdm') else 'tdmc')
    for prop in ('clocks', 'assigned-clocks'):
        expected['/sound', prop] = b''.join(ids[clkc] + cells(clk) for clk in (69, 11, 12))
    for regulator, voltage in (('/regulator-wifi', 3300000), ('/regulator-vddio-ao18', 1800000)):
        expected[regulator, 'regulator-always-on'] = b''
        for limit in ('min', 'max'):
            expected[regulator, f'regulator-{limit}-microvolt'] = cells(voltage)
    for path in (adc, '/saradc', *pin_groups, *links, audio+'580', audio+'3c0'):
        expected[path, 'status'] = strings('okay')
    if dual_radio:
        providers = read_properties(dtb, [(bt_uart, 'phandle'), ('/xtal-clk', 'phandle')])
        expected[bt_uart, 'status'] = strings('disabled')
        expected['/aliases', 'serial1'] = strings(bt_uart)
        expected[sdio, 'cmcc,combo-uart'] = providers[bt_uart, 'phandle']
        for name in ('no-1-8-v', 'no-sd', 'no-mmc'):
            expected[sdio, name] = b''
        xtal = providers['/xtal-clk', 'phandle']
        clocks = read_properties(dtb, [(bt_uart, 'clocks')])[bt_uart, 'clocks']
        if len(clocks) != 16 or clocks[:4] != xtal or clocks[4:8] != ids[clkc] or clocks[-4:] != xtal:
            raise ValueError('invalid RTL UART clock source')
        expected[bt_uart, 'cmcc,aic-clocks'] = clocks[:12] + clocks[4:12]
    # No codecs or block drivers for the unpopulated interfaces in this profile.
    for path in (audio+'400', audio+'480', '/soc/bus@ffe00000/mmc@7000', '/soc/pcie@f9800000', '/soc/pcie@fa000000'):
        expected[path, 'status'] = strings('disabled')
    for index in range(4):
        cpu = f'/cpus/cpu@{index}'
        expected[cpu, 'enable-method'] = strings('psci')
        expected[cpu, 'clocks'] = ids['/scpi/clocks/clocks-0'] + cells(0)
    for index, trip in enumerate(('warm', 'high', 'critical')):
        node = zone + '/trips/' + trip
        expected[node, 'temperature'] = cells((70 + index * 10) * 1000)
        expected[node, 'hysteresis'] = cells(5000)
        expected[node, 'type'] = strings('critical' if index == 2 else 'passive')
        if index < 2:
            mapping = zone + f'/cooling-maps/map{index}'
            expected[mapping, 'trip'] = ids[node]
            expected[mapping, 'cooling-device'] = ids['/cpus/cpu@0'] + (cells(1, 2) if not index else cells(3, 0xffffffff))
    for index, provider in enumerate(links):
        expected[f'/sound/dai-link-{index}', 'sound-dai'] = ids[provider]
    for name, code, mv in (('phone', 169, 0), ('volume-up', 115, 550), ('mute', 248, 835),
                           ('volume-down', 114, 1100), ('play-pause', 164, 1300)):
        node = '/keys/button-' + name
        expected[node, 'linux,code'] = cells(code)
        expected[node, 'press-threshold-microvolt'] = cells(mv * 1000)
    for n in range(1, 37):
        node = f'{ring}/led@{n:x}'
        expected[node, 'reg'] = cells(n)
        expected[node, 'label'] = strings(f'ring:channel-{n:02d}')
    for key, data in read_properties(dtb, list(expected)).items():
        if data != expected[key]:
            raise ValueError(f'{dtb} has incorrect {key[0]} {key[1]}')
    return len(expected) + len(phandles)
