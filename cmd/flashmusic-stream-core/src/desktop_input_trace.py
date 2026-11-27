"""Bounded local playback-path diagnostics. Never serialize input/error objects."""
import threading
import time
import uuid
from pathlib import Path
from desktop_resource import atomic_json


def encoder_failure_details(error):
    """Identify our failure boundary without storing paths, messages or locals."""
    names = {'ValueError', 'OSError', 'RuntimeError', 'InvalidDataError', 'EOFError',
             'PermissionError', 'FileNotFoundError', 'BlockingIOError', 'HardwareDecodeError', 'RangeReadError'}
    result = {'exceptionType': type(error).__name__ if type(error).__name__ in names else 'Error'}
    number = getattr(error, 'errno', None)
    if type(number) is int and -2**31 <= number < 2**31:
        result['errorNumber'] = number
    allowed = {'desktop_hls.py', 'desktop_hls_service.py', 'desktop_hardware_decode.py',
               'desktop_media_input.py', 'desktop_range_reader.py'}
    frame = getattr(error, '__traceback__', None)
    while frame is not None:
        name = Path(frame.tb_frame.f_code.co_filename).name
        if name in allowed:
            result['failureSite'] = {'module': name, 'line': frame.tb_lineno}
        frame = frame.tb_next
    return result


def metadata_failure_details(error):
    """Retain response numbers only; never read body text, URLs or headers."""
    result={}
    for attribute in ('diagnostic','safe_response'):
        try:value=getattr(error,attribute,None)
        except Exception:continue
        if not isinstance(value,dict):continue
        origin=value.get('origin_reason')
        if origin in ('invalid','scheme','host','credentials','fragment','port','missing-location'):
            result['originReason']=origin
        for source,target,minimum,maximum in (
            ('http_status','upstreamStatus',100,599),
            ('body_bytes','upstreamBodyBytes',0,2**31),
            ('code','upstreamCode',-2**31,2**31-1),
            ('redirect_hop','redirectHop',0,2),
        ):
            number=value.get(source)
            if type(number) is int and minimum<=number<=maximum:result[target]=number
        start,end=value.get('range_start'),value.get('range_end')
        if type(start) is int and type(end) is int and 0<=start<=end<1024**3:
            result.update(rangeStart=start,rangeEnd=end)
    return result


class InputTrace:
    def __init__(self, path):
        self.path=path
        self.lock=threading.Lock()
        self.rows=[]

    def begin(self):
        identity=uuid.uuid4().hex
        started=time.monotonic()
        def emit(event, reader=None, error=None):
            if event not in {'cached','prepared','preflight-fallback','preflight-alternate','encoder-fallback',
                             'ready','complete','closed','cancelled','rejected',
                             'resolving','descriptor-reused','descriptor-resolved','metadata-failed',
                             'encode-failed','encode-cancelled','seek-rejected','output-budget'}:return
            reason='none'
            # Enumerate constants rather than writing third-party text or args.
            fixed={'Unsupported progressive media':'container','Unsupported progressive audio':'audio-codec',
                   'Episode media unavailable':'no-compatible-track',
                   'Episode media metadata unavailable':'invalid-model',
                   'Invalid encoded media URL':'invalid-media-encoding',
                   'Invalid media URL':'invalid-media-url',
                   'Selected definition unavailable or unsupported':'unsupported-definition',
                   'Progressive first frames unavailable':'first-frames','Media range unavailable':'range-status',
                   'Media range representation changed':'representation','Media strong validator unavailable or changed':'validator',
                   'Media range transfer failed':'transport','Incomplete media range':'incomplete-range',
                   'Media byte budget exhausted':'byte-budget','Media request budget exhausted':'request-budget',
                   'Media read time budget exhausted':'time-budget','Media request rejected':'rejected',
                   'Media address unavailable':'address-unavailable',
                   'Hardware video decoder unavailable':'hardware-decoder',
                   'Media input cancelled':'cancelled','Decode cancelled':'cancelled',
                   'Unsupported media origin':'origin','Unsupported media size':'size',
                   'Media backward seek unavailable':'backward-seek','Media input stream ended':'stream-ended'}
            if error is not None:
                reason=fixed.get(str(error),'decode-or-input')
                failure=getattr(reader,'_failure',None)
                if failure is not None:reason=fixed.get(str(failure),reason)
            row={'id':identity,'event':event,'reason':reason,
                 'elapsedMilliseconds':min(86400000,max(0,int((time.monotonic()-started)*1000)))}
            if event in ('encode-failed', 'encoder-fallback') and error is not None:
                row.update(encoder_failure_details(error))
            if event!='metadata-failed':
                row.update(metadata_failure_details(error))
                row.update(metadata_failure_details(getattr(reader,'_failure',None)))
            if event=='metadata-failed' and error is not None:
                row.update(metadata_failure_details(error))
                if row.get('upstreamStatus')==200 and row.get('upstreamBodyBytes')==0:
                    row['reason']='upstream-empty'
                elif 'upstreamCode' in row and row['upstreamCode']!=0:
                    row['reason']='upstream-rejected'
                elif 'upstreamStatus' in row and row['upstreamStatus']!=200:
                    row['reason']='upstream-http'
            if reader is not None:row['mode']='single-response' if getattr(reader,'_sequential',False) else 'validated-ranges'
            for name,attribute,limit in (('bytes','received',3*1024**3),('requests','requests',20000)):
                value=getattr(reader,attribute,None)
                if type(value) is int and 0<=value<=limit:row[name]=value
            try:
                with self.lock:
                    self.rows=(self.rows+[row])[-64:]
                    atomic_json(self.path,{'version':1,'events':self.rows})
            except Exception:
                # Diagnostic disk failure must never stop otherwise valid media.
                pass
        return emit
