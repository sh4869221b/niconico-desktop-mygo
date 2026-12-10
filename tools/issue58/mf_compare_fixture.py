"""Create and verify the two synthetic HLS inputs for the MF startup comparison."""

import argparse
from fractions import Fraction
import json
from pathlib import Path
import subprocess
import tempfile


def output(*args):
    return subprocess.check_output(args, text=True)


def generate(root, ffmpeg, ffprobe):
    root.mkdir()
    encode = [ffmpeg, '-v', 'error', '-nostdin', '-n']
    with tempfile.TemporaryDirectory() as directory:
        video, audio = (str(Path(directory) / name) for name in ('video.mp4', 'audio.m4a'))
        subprocess.run([
            *encode, '-f', 'lavfi', '-i', 'color=c=maroon:s=1280x720:r=60:d=14',
            '-vf', "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.1)'", '-an',
            '-c:v', 'libx264', '-preset', 'veryfast', '-pix_fmt', 'yuv420p', '-g', '120',
            '-sc_threshold', '0', '-bf', '0', video,
        ], check=True)
        tone = r'aevalsrc=if(lt(mod(t\,1)\,0.1)\,0.18*sin(2*PI*880*t)\,0):s=48000:d=13.75'
        subprocess.run([*encode, '-f', 'lavfi', '-i', tone, '-vn', '-c:a', 'aac', '-b:a', '128k', audio], check=True)
        observations = {}
        for variant, offset in (('normal', '0'), ('audio-plus-250ms', '0.25')):
            dest = root / variant
            dest.mkdir()
            subprocess.run([
                *encode, '-i', video, '-itsoffset', offset, '-i', audio, '-map', '0:v:0', '-map', '1:a:0',
                '-c', 'copy', '-f', 'hls', '-hls_time', '2', '-hls_playlist_type', 'vod',
                '-hls_segment_filename', 'seg%03d.ts', 'index.m3u8',
            ], cwd=dest, check=True)
            playlist = str(dest.absolute() / 'index.m3u8')
            streams = json.loads(output(ffprobe, '-v', 'error', '-show_streams', '-of', 'json', playlist))['streams']
            video_stream, audio_stream = streams
            actual = (video_stream['codec_name'], video_stream['width'], video_stream['height'],
                      video_stream['r_frame_rate'], audio_stream['codec_name'], audio_stream['sample_rate'])
            if actual != ('h264', 1280, 720, '60/1', 'aac', '48000'):
                raise ValueError(f'unexpected codec or format in {variant}: {actual}')
            starts = [Fraction(s['start_pts']) * Fraction(s['time_base']) for s in streams]
            observations[variant] = {
                'audio_minus_video_ms': float((starts[1] - starts[0]) * 1000),
                'packet_sha256': output(ffmpeg, '-v', 'error', '-nostdin', '-i', playlist,
                                        '-map', '0', '-c', 'copy', '-f', 'streamhash', '-hash', 'sha256', '-').splitlines(),
            }
    normal, offset = (observations[name] for name in ('normal', 'audio-plus-250ms'))
    shift = offset['audio_minus_video_ms'] - normal['audio_minus_video_ms']
    if len(normal['packet_sha256']) != 2 or normal['packet_sha256'] != offset['packet_sha256'] or abs(shift - 250) > 0.1:
        raise ValueError(f'fixture must keep both encoded payloads and shift audio by 250 ms, got {shift:.3f} ms')
    summary = {'video': 'H.264 1280x720/60', 'audio': 'AAC 48000 Hz', 'measured_shift_ms': shift,
               'ffmpeg': output(ffmpeg, '-version').splitlines()[0], 'variants': observations}
    (root / 'fixture.json').write_text(json.dumps(summary, indent=2) + '\n', encoding='utf-8')
    print(f'Verified H.264/AAC packet hashes and {shift:.3f} ms audio shift')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output', type=Path)
    parser.add_argument('--ffmpeg', default='ffmpeg')
    parser.add_argument('--ffprobe', default='ffprobe')
    args = parser.parse_args()
    generate(args.output, args.ffmpeg, args.ffprobe)
