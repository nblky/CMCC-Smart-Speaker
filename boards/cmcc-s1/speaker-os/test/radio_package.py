# SPDX-License-Identifier: GPL-2.0-only
"""Check the installed SDIO firmware and verify each signed module against Image.gz."""
import gzip
from pathlib import Path
import subprocess
import tempfile


def check_radio(root, radio):
    assert (root / 'etc/init.d/S38cmcc-s1-radio').is_file()
    assert (root / 'usr/bin/hciattach').is_file()
    fw = root / 'lib/firmware/aic8800_fw/SDIO'
    files = {p.relative_to(fw): p.read_bytes() for p in fw.glob('*/*')}
    assert files == {p.relative_to(radio/'firmware'): p.read_bytes()
                     for p in (radio/'firmware').glob('*/*')}
    for path in ('aic8800D80/fmacfw_8800d80_u02.bin', 'aic8800D80/fmacfw_8800d80_h_u02.bin',
                 'aic8800D80/fw_patch_table_8800d80_u02.bin', 'aic8800D80/fw_adid_8800d80_u02.bin',
                 'aic8800D80/fw_patch_8800d80_u02.bin', 'aic8800D80/fw_patch_8800d80_u02_ext0.bin',
                 'aic8800D80N/fmacfw_calib_8800d80n_u02.bin'):
        assert files[Path(path)], path
    check_modules(radio, root/'lib/modules')
    print(f'S1 AIC SDIO: {len(files)} firmware files and 3 installed modules verified against board kernel')


def check_modules(radio, modules):
    cert = radio/'signing_key.x509'
    assert cert.read_bytes() in gzip.decompress((radio/'Image.gz').read_bytes())
    release = (radio/'kernel.release').read_bytes().strip()
    with tempfile.TemporaryDirectory() as tmp:
        pem, content = Path(tmp)/'certificate.pem', Path(tmp)/'module'
        subprocess.run(['openssl', 'x509', '-in', cert, '-inform', 'DER', '-out', pem], check=True)
        for name in ('aic8800_bsp.ko', 'aic8800_fdrv.ko', 'aic8800_btlpm.ko'):
            data = (modules/name).read_bytes()
            assert data == (radio/'modules'/name).read_bytes(), name
            assert b'vermagic='+release+b' ' in data
            if name == 'aic8800_fdrv.ko':
                assert b'alias=sdio:c*vC8A1d0082*' in data
            if name == 'aic8800_bsp.ko':
                assert b'alias=sdio:c07v*d*' in data and b'/aic8800D80\x00' in data
            magic = b'~Module signature appended~\n'
            assert data.endswith(magic)
            trailer = data[:-len(magic)]
            size = int.from_bytes(trailer[-4:], 'big')
            assert 0 < size < len(trailer)-12
            content.write_bytes(trailer[:-12-size])
            # Trust exactly this build's embedded certificate, no external chain.
            subprocess.run(['openssl', 'cms', '-verify', '-binary', '-nointern', '-noverify',
                            '-certfile', pem, '-inform', 'DER', '-content', content, '-out', '/dev/null'],
                           input=trailer[-12-size:-12], check=True)
