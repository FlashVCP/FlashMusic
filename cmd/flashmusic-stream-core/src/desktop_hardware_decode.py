"""Optional HEVC D3D11 decode. Original H264 encode and software path remain.

Failures disable hardware for this process. The job owner alone may reset
unpublished output or expose a typed failure requiring a fresh CPU window.
"""
import os
from pathlib import Path
import threading
from functools import lru_cache
from desktop_media_input import MediaInput,open_media

class HardwareDecodeError(RuntimeError):pass
_disabled=threading.Event()

@lru_cache(maxsize=1)
def _available():
 if os.name!='nt':return False
 try:
  from av.codec.hwaccel import hwdevices_available
  return 'd3d11va' in hwdevices_available()
 except Exception:return False

def hardware_available():return not _disabled.is_set() and _available()
def disable_hardware():_disabled.set()

def failed(source,error,cancelled):
 if cancelled():
  from desktop_hls import EncodingCancelled
  raise EncodingCancelled('Decode cancelled') from None
 # Do not classify a rejected/expired/broken transport as a GPU fault or replay it.
 if isinstance(source,MediaInput) and source.input_failed:raise error
 disable_hardware()
 raise HardwareDecodeError('Hardware video decoder unavailable') from None

def open_decoder(source,hardware,cancelled):
 if not hardware:
  reader=open_media(source)
  # Complete local HEVC has future frames available. Bound frame parallelism
  # rather than relying on SLICE-only defaults; progressive inputs retain
  # their existing read-ahead and cancellation behavior.
  if not isinstance(source,(str,Path)):return reader
  try:
   if len(reader.streams.video)==1:
    codec=reader.streams.video[0].codec_context
    workers=min(4,os.cpu_count() or 1)
    if codec.name=='hevc' and workers>1:
     codec.thread_count=workers
     codec.thread_type='AUTO'
  except Exception:
   # An older decoder may reject frame-thread configuration. Reopen once
   # with untouched defaults; do not classify this as hardware failure.
   reader.close()
   return open_media(source)
  return reader
 try:
  from av.codec.hwaccel import HWAccel
  return open_media(source,hwaccel=HWAccel('d3d11va',allow_software_fallback=False))
 except Exception as error:failed(source,error,cancelled)

def decode_video(packet,source,hardware,cancelled):
 if not hardware:return packet.decode()
 try:
  frames=packet.decode()
  if frames and not packet.stream.codec_context.is_hwaccel:
   raise HardwareDecodeError('Requested hardware decoder did not activate')
  return frames
 except Exception as error:failed(source,error,cancelled)
