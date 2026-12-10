"""Verify and run the isolated Windows MF comparison kit."""

import argparse
import hashlib
from itertools import product
import json
import os
from pathlib import Path
import re
import subprocess
import threading

from hls_server import Server


EXE = 'mygo-mf-comparison.test.exe'
MANIFEST = 'SHA256SUMS.txt'
MODES = ('baseline', 'independent')
VARIANTS = ('normal', 'audio-plus-250ms')
TRIALS = tuple(product(VARIANTS, MODES, (False, True)))


def hashes(root):
    files = sorted(p for p in root.rglob('*') if p.is_file() and p != root / MANIFEST)
    return {p.relative_to(root).as_posix(): hashlib.sha256(p.read_bytes()).hexdigest() for p in files}


def seal(root):
    contents = ''.join(f'{digest}  {name}\n' for name, digest in hashes(root).items())
    (root / MANIFEST).write_text(contents, encoding='ascii', newline='\n')


def verify(root):
    expected = {}
    for line in (root / MANIFEST).read_text(encoding='ascii').splitlines():
        digest, name = line.split('  ', 1)
        if not re.fullmatch('[a-f0-9]{64}', digest) or name in expected:
            raise ValueError('invalid kit checksum list')
        expected[name] = digest
    required = {EXE, 'media/fixture.json', *(f'media/{v}/index.m3u8' for v in VARIANTS)}
    if not required <= expected.keys() or hashes(root) != expected:
        raise ValueError('kit files differ from SHA256SUMS.txt')
    return expected[EXE]


def aggregate(output, label):
    # The child may emit general runtime or failure messages. Keep the
    # intended aggregate only, with the prefix optionally preceded by t.Logf.
    pattern = re.compile(r'^(?:\s+frame_server_measure_windows_test\.go:\d+: )?' + re.escape(label) + r' (\{.*\})$')
    for line in output.splitlines():
        if match := pattern.fullmatch(line):
            return json.loads(match[1])
    return {}


def run_trial(exe, port, variant, mode, probe):
    env = {key: value for key, value in os.environ.items() if not key.upper().startswith('MYGO_FRAME_')}
    env.update({
        'MYGO_FRAME_SERVER': mode, 'MYGO_FRAME_GPU': 'observe', 'MYGO_FRAME_COMPARE_10S': '1',
        'MYGO_FRAME_DELAY_MS': '0', 'MYGO_FRAME_HIGH_URL': f'http://127.0.0.1:{port}/{variant}/index.m3u8',
        'MYGO_FRAME_GPU_PROBE': 'first-readback' if probe else '',
    })
    trial = {'variant': variant, 'mode': mode, 'first_readback': probe}
    try:
        run = subprocess.run([str(exe), '-test.run=^TestFrameServerNativePlayer$', '-test.v', '-test.timeout=45s'],
                             capture_output=True, text=True, errors='replace', env=env, timeout=55)
    except subprocess.TimeoutExpired:
        return dict(trial, status='process_timeout')
    gpu = aggregate(run.stdout, 'mf-gpu summary')
    player = aggregate(run.stdout, 'frame-server summary')
    trials = player.get('attempts') or []
    engines = gpu.get('engines') or {}
    shared = any(e.get('shared_views', 0) for e in engines.values())
    closed = bool(engines) and all(gpu.get('closed_engines', {}).get(i) for i in engines)
    size_ok = len(trials) == 1 and (trials[0].get('Width'), trials[0].get('Height')) == (1280, 720)
    passed = run.returncode == 0 and gpu.get('reached_10s') and size_ok and shared and closed
    return dict(trial, status='reached_10s' if passed else 'incomplete', test_exit=run.returncode,
                rendered_720p=size_ok, shared_bgra=shared, closed=closed, gpu=gpu,
                first_frame_ms=trials[0].get('ReadyMS') if trials else None,
                startup=player.get('startup', {}))


def run_matrix(root, repeat):
    exe_hash = verify(root)
    with Server(root / 'media', port=0) as server:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            for repetition in range(1, repeat + 1):
                trials = TRIALS if repetition % 2 else reversed(TRIALS)
                for variant, mode, probe in trials:
                    result = run_trial(root / EXE, server.server_port, variant, mode, probe)
                    print(json.dumps(dict(result, repetition=repetition, exe_sha256=exe_hash)), flush=True)
        finally:
            server.shutdown()
            worker.join()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('seal', 'verify', 'run'))
    parser.add_argument('kit', type=Path)
    parser.add_argument('--repeat', type=int, choices=range(1, 11), default=2)
    args = parser.parse_args()
    kit = args.kit.resolve()
    if args.action == 'seal':
        seal(kit)
    elif args.action == 'verify':
        print(f'{verify(kit)}  {EXE}')
    else:
        run_matrix(kit, args.repeat)
