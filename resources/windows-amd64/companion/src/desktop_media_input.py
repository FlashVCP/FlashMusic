"""Internal media inputs shared by the duration probe and HLS encoder.

The caller owns the seekable reader and closes it after the whole job. URL,
credential resolution, retry and complete offline-file validation stay outside.
"""
from pathlib import Path
import re


class MediaInput:
    def __init__(self, reader, *, decryption_key=None, fallback=None, observer=None):
        if not reader.readable() or not reader.seekable():
            raise ValueError('Seekable media input required')
        if decryption_key is not None and (
                not isinstance(decryption_key,str)
                or not re.fullmatch(r'[0-9a-fA-F]{32}',decryption_key)):
            raise ValueError('Invalid media input key')
        self._reader = reader
        self._key = decryption_key
        self._closed = False
        self._fallback = fallback
        self._observer = observer

    def report(self, event, error=None):
        if self._observer is not None:
            try:self._observer(event,self._reader,error)
            except Exception:pass

    @property
    def can_fallback(self):
        return (not self._closed and self._fallback is not None
                and getattr(self._reader,'fallback_allowed',True))

    @property
    def source_expired(self):
        return not self._closed and getattr(self._reader,'source_expired',False) is True

    @property
    def recoverable_failure(self):
        return self.can_fallback and getattr(self._reader,'recoverable_failure',False) is True

    def fallback(self):
        if not self.can_fallback:raise ValueError('Media fallback unavailable')
        callback=self._fallback
        self.close()
        return callback()

    @property
    def input_failed(self):
        return (getattr(self._reader,'source_expired',False) is True
                or getattr(self._reader,'recoverable_failure',False) is True
                or getattr(self._reader,'fallback_allowed',True) is False)

    def open(self, *, hwaccel=None):
        if self._closed:
            raise ValueError('Media input is closed')
        import av
        self._reader.seek(0)
        options = {'decryption_key':self._key} if self._key else {}
        extra = {'hwaccel':hwaccel} if hwaccel is not None else {}
        return av.open(self._reader,format='mov',options=options,**extra)

    def close(self):
        if not self._closed:
            self.report('closed')
            self._closed = True
            self._key = None
            self._fallback = None
            self._observer = None
            self._reader.close()


def open_media(source, *, hwaccel=None):
    if isinstance(source,MediaInput):
        return source.open(hwaccel=hwaccel) if hwaccel is not None else source.open()
    import av
    extra = {'hwaccel':hwaccel} if hwaccel is not None else {}
    return av.open(str(Path(source)),**extra)
