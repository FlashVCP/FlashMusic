"""Compatible encoder selection; preserves existing seek and compatibility paths.

A pre-publication mux failure may use the original
encoder once; after publication the existing session failure/recovery owns it.
"""
import math,re
from pathlib import Path
from desktop_hls import encode_hls,EncodingCancelled
from desktop_hls_budget import EncodingBudgetExceeded
from desktop_hls_copy import copy_hls,CopyUnsupported

def adaptive_hls(source,directory,on_ready=lambda:None,*,cancelled=lambda:False,
                 max_output_bytes=512*1024*1024,start_seconds=0,
                 on_window=lambda origin,duration:None,observe=lambda mode:None,
                 hardware_decode=False,on_decoder=lambda mode:None,
                 _copy=copy_hls,_encode=encode_hls):
 if type(hardware_decode) is not bool:raise ValueError("Invalid hardware selection")
 if isinstance(start_seconds,bool) or not isinstance(start_seconds,(int,float)) or not math.isfinite(start_seconds) or start_seconds<0:raise ValueError('Invalid start position')
 if cancelled():raise EncodingCancelled('Cancelled before selection')
 kwargs={'cancelled':cancelled,'max_output_bytes':max_output_bytes,'start_seconds':start_seconds,'on_window':on_window,'hardware_decode':hardware_decode,'on_decoder':on_decoder}
 if hardware_decode:return _encode(source,directory,on_ready,**kwargs)
 # The established contract requires origin >= requested time. Copying from an
 # earlier keyframe would violate it; decoding preserves the exact requested frame.
 if start_seconds or not isinstance(source,(str,Path)):
  observe('existing-encoder-seek-or-media-input');return _encode(source,directory,on_ready,**kwargs)
 target=Path(directory)
 if target.exists() or target.is_symlink():raise ValueError('Output already exists')
 parent=target.parent.resolve(strict=True);published=False
 def ready():
  nonlocal published
  published=True;on_decoder('packet-copy');on_ready()
 try:
  observe('packet-copy')
  return _copy(source,target,ready,cancelled=cancelled,max_output_bytes=max_output_bytes)
 except (EncodingCancelled,EncodingBudgetExceeded):raise
 except Exception:
  if published or cancelled():raise
  if target.exists():
   if target.is_symlink() or target.resolve().parent!=parent or not target.is_dir():raise ValueError('Unsafe partial output')
   children=list(target.iterdir())
   if any(p.is_symlink() or not p.is_file() or not re.fullmatch(r'(?:init\.mp4|index\.m3u8|seg[0-9]{6}\.m4s)(?:\.tmp)?',p.name) for p in children):raise ValueError('Unexpected partial output')
   for p in children:p.unlink()
   target.rmdir()
  observe('existing-encoder-prepublication-fallback')
  return _encode(source,target,on_ready,**kwargs)

adaptive_hls.supports_media_input=True
adaptive_hls.supports_hardware_decode=True
