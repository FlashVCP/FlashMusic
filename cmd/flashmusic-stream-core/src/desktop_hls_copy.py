"""H264/AAC packet-copy implementation, validated against full AV/VFR fixtures.

Existing transcoding remains the default. This experiment accepts local files
only and deliberately rejects start-window requests until clock recovery is tested.
"""
from pathlib import Path
import av
import math
from desktop_hls import EncodingCancelled
from desktop_hls_budget import EncodingBudgetExceeded

class CopyUnsupported(ValueError):pass
class CopyCancelled(EncodingCancelled):pass

def copy_hls(source,directory,on_ready=lambda:None,*,cancelled=lambda:False,max_output_bytes=32*1024*1024,start_seconds=0):
 if type(max_output_bytes) is not int or max_output_bytes<=32:raise ValueError('Invalid output budget')
 if start_seconds!=0:raise CopyUnsupported('Indexed start requires the existing encoder')
 source=Path(source);directory=Path(directory)
 if not source.is_file():raise CopyUnsupported('Verified local file required')
 with av.open(str(source)) as reader:
  videos=reader.streams.video;audio=reader.streams.audio
  if len(videos)!=1 or videos[0].codec_context.name!='h264':raise CopyUnsupported('H264 video required')
  if videos[0].codec_context.format is None or videos[0].codec_context.format.name!='yuv420p':raise CopyUnsupported('8-bit 4:2:0 required')
  if any(s.codec_context.name!='aac' for s in audio):raise CopyUnsupported('AAC audio required')
  if cancelled():raise CopyCancelled('Cancelled before output')
  clock=math.lcm(1000,*(s.time_base.denominator for s in [videos[0],*audio]))
  if clock>2147483647:raise CopyUnsupported('Unsupported common movie clock')
  directory.mkdir(exist_ok=False)
  options={'hls_time':'2','hls_list_size':'0','hls_playlist_type':'event','hls_segment_type':'fmp4',
   'hls_fmp4_init_filename':'init.mp4','hls_segment_filename':(directory/'seg%06d.m4s').as_posix(),
   'hls_flags':'temp_file+independent_segments','avoid_negative_ts':'disabled'}
  # HLS already has playlist indexing. Suppress redundant sidx: FFmpeg's DASH
  # sidx path otherwise rewrites the first PTS in some VFR/B-frame fragments.
  options['hls_segment_options']=f'movie_timescale={clock}:use_editlist=1:avoid_negative_ts=disabled:movflags=+skip_sidx'
  ready=False;packets_seen=0
  def check(force=False):
   if cancelled():raise CopyCancelled('Copy cancelled')
   # Match the existing encoder's bounded 32-packet quota sampling. Cancellation
   # still runs for every packet; completed output always receives a final check.
   if (force or packets_seen%32==0) and sum(p.stat().st_size for p in directory.iterdir() if p.is_file())>max_output_bytes-32:raise EncodingBudgetExceeded('Output budget exceeded')
  with av.open((directory/'index.m3u8').as_posix(),'w',format='hls',options=options) as writer:
   mapping={s.index:writer.add_stream_from_template(s) for s in [videos[0],*audio]}
   mapping[videos[0].index].codec_context.codec_tag='avc1'
   for s in audio:mapping[s.index].codec_context.codec_tag='mp4a'
   for packet in reader.demux():
    packets_seen+=1
    check()
    if packet.dts is None or packet.stream.index not in mapping:continue
    packet.stream=mapping[packet.stream.index];writer.mux(packet)
    if not ready and (directory/'index.m3u8').is_file() and (directory/'init.mp4').is_file():
     ready=True;on_ready()
  check(force=True)
  if '#EXT-X-ENDLIST' not in (directory/'index.m3u8').read_text() or not all((directory/name).is_file() for name in ['init.mp4','seg000000.m4s']):raise ValueError('Incomplete copy')
  if not ready:on_ready()
  check(force=True);(directory/'complete.marker').write_text('experimental-copy-v1\n',encoding='ascii')
 return directory/'index.m3u8'
