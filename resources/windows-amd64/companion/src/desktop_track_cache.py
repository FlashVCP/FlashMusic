"""Short-lived, process-only successful media descriptors; never persisted."""
from collections import OrderedDict
from concurrent.futures import Future, TimeoutError
import copy
import threading
import time
from desktop_resource import ResourceError,DownloadPaused


class ModelReadBusy(ResourceError):
    """Local capacity is occupied; no upstream request has been attempted."""


class ModelReads:
    """Share only overlapping reads; never retain media URLs after completion.

    Each caller runs on its existing request thread. Followers receive the
    owner's result or failure, rather than starting another identical read as
    soon as an unsuccessful owner finishes. A later explicit call is fresh.
    """
    def __init__(self, limit=32):
        self.limit=limit;self.lock=threading.Lock();self.pending={}

    def resolve(self, key, loader):
        with self.lock:
            entry=self.pending.get(key)
            owner=entry is None
            if owner:
                if len(self.pending)>=self.limit:raise ModelReadBusy('Too many pending media reads')
                future=Future();self.pending[key]=(future,threading.get_ident())
            else:
                future,thread=entry
                if thread==threading.get_ident():raise ResourceError('Recursive media read')
        if not owner:return copy.deepcopy(future.result())
        try:
            value=loader()
            # Consumers can normalize/mutate their own model without changing
            # the result observed by another simultaneous caller.
            future.set_result(copy.deepcopy(value))
            return value
        except BaseException as error:
            future.set_exception(error)
            raise
        finally:
            with self.lock:self.pending.pop(key,None)


class TrackCache:
    def __init__(self, *, clock=time.monotonic, ttl=300, limit=32):
        self.clock=clock;self.ttl=ttl;self.limit=limit
        self.lock=threading.Lock();self.rows=OrderedDict();self.pending={}

    def resolve(self, video, quality, resolver, *, paused=lambda:False):
        key=(str(video),quality)
        if paused():raise DownloadPaused('Playback cancelled')
        with self.lock:
            now=self.clock()
            for old in [k for k,(until,_) in self.rows.items() if until<=now]:self.rows.pop(old)
            if key in self.rows:
                self.rows.move_to_end(key)
                return dict(self.rows[key][1]),True
            future=self.pending.get(key)
            owner=future is None
            if owner:future=self.pending[key]=Future()
        if not owner:
            # Keep the outcome of the request we joined, even if its pending
            # entry is removed before this waiter wakes. A failed owner must
            # not turn every waiter into a new network request.
            while not future.done():
                if paused():raise DownloadPaused('Playback cancelled')
                try:future.result(timeout=.1)
                except TimeoutError:
                    # A resolver may itself raise TimeoutError. Read the
                    # finished future below so it is not swallowed as a wait.
                    pass
            if paused():raise DownloadPaused('Playback cancelled')
            return dict(future.result()),True
        try:
            value=resolver(str(video),quality)
            if not isinstance(value,dict) or not isinstance(value.get('url'),str) or not value['url']:
                raise ResourceError('Episode media unavailable')
            # The owner can leave while another caller still needs this
            # completed descriptor. Publish it without making cancellation
            # of one view cancel an unrelated view or start a second read.
            cancelled=paused()
            if not cancelled:
                with self.lock:
                    self.rows[key]=(self.clock()+self.ttl,dict(value))
                    self.rows.move_to_end(key)
                    while len(self.rows)>self.limit:self.rows.popitem(last=False)
            future.set_result(dict(value))
            if cancelled:raise DownloadPaused('Playback cancelled')
            return dict(value),False
        except BaseException as error:
            if not future.done():future.set_exception(error)
            raise
        finally:
            with self.lock:
                self.pending.pop(key,None)

    def invalidate(self, video, quality, expected):
        key=(str(video),quality)
        with self.lock:
            entry=self.rows.get(key)
            # A failing old job must not evict a newer descriptor.
            if entry is not None and entry[1]==expected:self.rows.pop(key)
