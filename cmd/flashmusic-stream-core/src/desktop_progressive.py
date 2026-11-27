"""Try online seekable decoding; keep full verified files and offline unchanged."""
from desktop_media_input import MediaInput
from desktop_range_reader import RangeReader,RangeReadError,media_url,media_redirect
from desktop_resource import ResourceError,DownloadPaused,cancellable_lock,alternate_address


def origin_failure(error):
    failure=ResourceError('Unsupported media origin')
    failure.diagnostic=error.diagnostic.copy()
    return failure


def validated_request(request,paused):
    """Complete-file recovery retains the progressive source boundary at every hop."""
    def send(method,url,**options):
        for hop in range(3):
            if paused():raise DownloadPaused('Playback cancelled')
            try:url=media_url(url)
            except RangeReadError as error:raise origin_failure(error) from None
            options['allow_redirects']=False
            response=request(method,url,**options)
            if response.status_code not in (301,302,303,307,308):return response
            try:
                location=response.headers.get('Location','')
                if not location or hop==2:raise ResourceError('Media redirect budget exhausted')
                # Resolve relative redirects, then validate BEFORE the next request.
                try:target=media_redirect(url,location,upstream_status=response.status_code,redirect_hop=hop)
                except RangeReadError as error:raise origin_failure(error) from None
                if target==url:raise ResourceError('Media redirect budget exhausted')
                url=target
            finally:response.close()
        raise ResourceError('Media redirect budget exhausted')
    return send


def preflight(source):
    import av
    with source.open() as media:
        if (len(media.streams.video)!=1 or not media.duration
                or not 0<media.duration/av.time_base<=86400):
            raise ResourceError('Unsupported progressive media')
        if any(stream.codec_context.name!='aac' for stream in media.streams.audio):
            raise ResourceError('Unsupported progressive audio')
        wanted={stream.index for stream in [media.streams.video[0],*media.streams.audio]}
        for packet in media.demux():
            if packet.stream.index not in wanted:continue
            if packet.decode():wanted.remove(packet.stream.index)
            if not wanted:return
        raise ResourceError('Progressive first frames unavailable')


def open_online(store,video,quality,*,paused=lambda:False,progress=lambda done,total:None,complete_file=False):
    factory=getattr(store.server,'_input_trace',None)
    observe=factory.begin() if factory is not None else lambda *args:None
    out=store.path(video,quality)
    with cancellable_lock(store.lock(out.name),paused):
        if store.valid(out,adopt=True):
            observe('cached')
            return str(out)
    if paused():raise DownloadPaused('Playback cancelled')
    cache=getattr(store.server,'_online_track_cache',None)
    def complete(initial_track=None):
        if paused():raise DownloadPaused('Playback cancelled')
        # The same validated downloader checks every redirect and seals the
        # file. Only a still-valid descriptor may be carried into this path.
        extra={} if initial_track is None else {'initial_track':dict(initial_track)}
        try:
            return store.ensure(video,quality,paused=paused,progress=progress,
                                request=validated_request(store.server.H.http_request,paused),**extra)
        except Exception as error:
            observe('cancelled' if paused() else 'rejected',None,error)
            raise
    if complete_file:
        observe('resolving')
        return complete()
    observe('resolving')
    try:
        if cache is not None:
            track,hit=cache.resolve(video,quality,store.server._vm_track,paused=paused)
            observe('descriptor-reused' if hit else 'descriptor-resolved')
        else:track=store.server._vm_track(str(video),quality)
        if not track or not track.get('url'):raise ResourceError('Episode media unavailable')
    except Exception as error:
        observe('cancelled' if paused() else 'metadata-failed',None,error)
        raise
    def invalidate():
        if cache is not None:cache.invalidate(video,quality,track)
    def source_event(event,reader=None,error=None):
        if event in ('encode-failed','encoder-fallback','rejected'):invalidate()
        observe(event,reader,error)
    def original_path():
        if paused():raise DownloadPaused('Playback cancelled')
        invalidate()
        if reader is not None and reader.source_expired:
            from desktop_resource import reject_media_track
            reject_media_track(store.server,video,quality,{**track,'url':address})
        failure=getattr(reader,'_failure',None)
        reuse=(reader is not None and reader.fallback_allowed and not reader.source_expired
               and not getattr(failure,'diagnostic',{}).get('origin_reason')
               and address==track['url'])
        # Range/codec incompatibility does not invalidate metadata. Avoid
        # discarding a usable address just because this decoder needs a full
        # file. Expiry and origin failures still resolve afresh, and a later
        # 403/404/410 in the full transfer retains its one-refresh budget.
        return complete(track if reuse else None)
    address=track['url']
    for attempt in range(2):
        source=None;reader=None
        try:
            reader=RangeReader(store.server.H.http_request,address,int(track.get('size',0)),cancelled=paused)
            key=None
            if track.get('encrypt'):
                # Reuse the existing key-unwrapping library, not its full-file
                # decrypt routine (which necessarily reads the complete media).
                key=store.server.OD.unwrap_spade.spade_to_key(track['spade_a'],0)
            source=MediaInput(reader,decryption_key=key,fallback=original_path,observer=source_event)
            preflight(source)
            reader.allow_full_playback()
            observe('prepared',reader)
            return source
        except Exception as error:
            allowed=reader is None or reader.fallback_allowed
            failure=getattr(reader,'_failure',None) or error
            backup=None
            if (attempt==0 and allowed and not paused()
                    and isinstance(failure,RangeReadError)
                    and failure.diagnostic.get('origin_reason')=='host'):
                # Only the provider's same-track alternate, never the rejected
                # Location. Start a fresh reader/key/validator; mix no bytes.
                backup=alternate_address(track)
            if not paused():invalidate()
            observe('cancelled' if paused() else 'preflight-alternate' if backup
                    else 'preflight-fallback' if allowed else 'rejected',reader,error)
            if source is not None:source.close()
            elif reader is not None:reader.close()
            if paused():raise DownloadPaused('Playback cancelled') from None
            if not allowed:raise ResourceError('Media request rejected') from None
            if backup:
                address=backup
                continue
            return original_path()
