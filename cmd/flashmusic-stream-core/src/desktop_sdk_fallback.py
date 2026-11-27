"""Preserve the original spare route, then use the same device with SDK V5."""
import importlib.util
from pathlib import Path
import threading

from desktop_spare_player import SpareError


class SdkFallback:
    def __init__(self, previous, *, enabled=None, reader_factory=None):
        self.previous=previous
        self.enabled=importlib.util.find_spec('unicorn') is not None if enabled is None else enabled
        self.reader_factory=reader_factory
        self.readers={}
        self.lock=threading.Lock()

    def _reader(self, directory):
        root=Path(directory).resolve()
        with self.lock:
            if root not in self.readers:
                if self.reader_factory is None:
                    from desktop_sdk_player_v5 import Reader
                    factory=Reader
                else:factory=self.reader_factory
                self.readers[root]=factory(root)
            return self.readers[root]

    def __call__(self, directory, video):
        root=Path(directory)
        if not self.enabled:return self.previous(directory,video)
        # A previously established SDK session avoids replaying the known old
        # empty-media request. The outer provider still tries original account
        # and public playback first, before entering this spare reader.
        saved_state=('playback-sdk-v5.dpapi','playback-sdk-v5-pending.dpapi',
                     'playback-sdk-v5.tmp','playback-sdk-v5-pending.tmp',
                     'playback-sdk-v5-attempt.json','playback-sdk-v5-continue.json',
                     'playback-sdk-v5-recovery.dpapi','playback-sdk-v5-recovery.tmp')
        if any((root/name).exists() for name in saved_state):
            # The reader validates the identity and protected state. A saved
            # continuation or interrupted save must not repeat the old empty
            # route. Unknown attempts remain blocked by the durable journal;
            # their existence is not permission to initialize a new session.
            return self._reader(directory)(directory,video)
        try:return self.previous(directory,video)
        except SpareError as error:
            if error.reason not in ('empty-response','invalid-model'):
                raise
            # No registration or identity rotation here. The earlier reader
            # must have produced a valid saved anonymous profile first.
            if not (root/'playback-spare.dpapi').is_file():raise
        return self._reader(directory)(directory,video)

    def reject(self, video, address):
        with self.lock:readers=list(self.readers.values())
        return any(reader.reject(video,address) for reader in readers)

    def preparation_status(self,directory):
        if not self.enabled:return {'state':'unsupported','canPrepareNewAttempt':False,'canContinue':False}
        return self._reader(directory).preparation_status()

    def prepare_recovery(self,directory,ticket,*,confirmed=False):
        if not self.enabled:raise SpareError('sdk-recovery-unavailable')
        return self._reader(directory).prepare_recovery(ticket,confirmed=confirmed)
