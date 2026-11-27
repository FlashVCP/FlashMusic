"""Recover an empty public media response using this user's saved account.

The public route runs first unless its empty response just recovered through
the existing account. That preference expires without extension. No account
login, refresh, registration, save or logout occurs here.
"""
import json
import os
from pathlib import Path
import re
import threading
import time
from desktop_route_diagnostic import failure_summary

ENDPOINT='/novel/player/video_model/v1/'
_lock=threading.Lock()

def _reserve_budget(path):
    """Optional durable acceptance cap; reserve before dispatch, never replay."""
    if not path:return
    path=Path(path)
    if not path.is_absolute():raise ValueError('Invalid acceptance budget')
    plan=json.loads(path.read_text(encoding='utf-8-sig'))
    count=plan.get('requestsReserved');maximum=plan.get('maximumRequests')
    if (plan.get('state')!='authorized' or type(count) is not int or type(maximum) is not int
            or not 0<=count<maximum<=8):raise ValueError('Account media acceptance budget exhausted')
    plan['requestsReserved']=count+1
    temporary=path.with_suffix('.tmp')
    with temporary.open('x',encoding='utf8') as stream:
        json.dump(plan,stream,indent=2);stream.flush();os.fsync(stream.fileno())
    os.replace(temporary,path)

def reserve_budget(path):
    # Serialize only the durable counter update. Each media request owns its
    # transport and login snapshot, so network I/O must not hold this lock.
    if not path:return
    with _lock:_reserve_budget(path)


def read_saved(directory,video):
    # Imported only after an empty public response, never for search or guest
    # startup. All these are our own account modules from the paired runtime.
    from phone_account_transport import AccountTransport, HOST
    from phone_account_flow import AccountFlow
    from phone_account_session import SessionStore
    from phone_account_media import read_media
    device=Path(directory)/'account-device.dpapi'
    if not device.is_file() or not device.with_name('account-session.dpapi').is_file():return None
    class ReadOnlyStore(SessionStore):
        def save(self,*args):raise RuntimeError('Read-only account media')
        def write(self,*args):raise RuntimeError('Read-only account media')
        def clear(self,*args):raise RuntimeError('Read-only account media')
    transport=AccountTransport(device)
    try:
        flow=AccountFlow(transport);store=ReadOnlyStore(device);store.load(flow,HOST)
        if not store.saved or not flow.uid or not transport.authenticated_cookies():return None
        reserve_budget(os.environ.get('HONGGUO_ACCOUNT_MEDIA_BUDGET_FILE'))
        return read_media(flow,video)
    finally:transport.client.close()

def install(client,directory,reader=read_saved,clock=time.monotonic):
    original=client.api
    state_lock=threading.Lock()
    preferred_until=0.0
    counts={}
    def observe(event,error=None):
        # Local numeric diagnostics only; never video IDs, addresses, accounts,
        # cookies or response text. Failure to write cannot affect playback.
        try:
            with state_lock:
                counts[event]=min(100000,counts.get(event,0)+1)
                root=Path(directory)
                if not root.is_absolute() or not root.is_dir():return
                path=root/'player-route-state.json';temporary=path.with_suffix('.tmp')
                if any(p.is_symlink() or p.exists() and p.stat().st_nlink!=1 for p in (path,temporary)):return
                value={'version':1,'event':event,'counts':dict(counts),'updatedAt':int(time.time()),
                       'preferenceRemainingSeconds':max(0,round(preferred_until-clock(),2))}
                if error is not None:value['failure']=failure_summary(error)
                with temporary.open('w',encoding='utf8') as stream:
                    json.dump(value,stream);stream.flush();os.fsync(stream.fileno())
                os.replace(temporary,path)
        except Exception:pass
    def validated(result):
        from desktop_video_model import parse_video_model
        try:parse_video_model(result);return True
        except ValueError:return False
    def quality_model(video):
        # Explicit quality recovery shares the existing read-only account scope.
        # Reload saved state for each read, so logout/remember-login is respected.
        from desktop_video_model import parse_video_model
        if not re.fullmatch(r'[1-9][0-9]{7,23}',str(video)):raise ValueError('Invalid episode')
        result=reader(directory,str(video))
        return parse_video_model(result) if result is not None else None
    client._desktop_quality_model=quality_model
    def api(method,path,body=None,extra_query=None,max_retries=3,signed=True):
        nonlocal preferred_until
        eligible=(path==ENDPOINT and method=='POST' and not extra_query and isinstance(body,dict)
                  and re.fullmatch(r'[1-9][0-9]{7,23}',str(body.get('video_id',''))))
        with state_lock:preferred=eligible and clock()<preferred_until
        account_attempted=False
        if preferred:
            account_attempted=True
            try:
                result=reader(directory,str(body['video_id']))
            except Exception as error:
                with state_lock:preferred_until=0.0
                if getattr(error,'reason',None) not in ('upstream-empty','transport-or-response'):
                    observe('preferred-rejected',error);raise
                result=None
            if result is not None:
                if not validated(result):
                    with state_lock:preferred_until=0.0
                    observe('preferred-invalid');raise ValueError('Episode media metadata unavailable')
                observe('preferred-account');return result
            with state_lock:preferred_until=0.0
            observe('preferred-unavailable')
        try:
            result=original(method,path,body=body,extra_query=extra_query,
                            max_retries=max_retries,signed=signed)
            if eligible:
                with state_lock:preferred_until=0.0
                observe('public-success')
            return result
        except Exception as error:
            details=getattr(error,'diagnostic',None)
            if (not eligible or account_attempted
                    or not isinstance(details,dict) or type(details.get('http_status')) is not int
                    or type(details.get('body_bytes')) is not int
                    or details['http_status']!=200 or details['body_bytes']!=0):raise
            observe('public-empty')
            try:result=reader(directory,str(body['video_id']))
            except Exception as account_error:
                observe('account-failed',account_error);raise
            if result is None:raise
            if validated(result):
                with state_lock:
                    if clock()>=preferred_until:preferred_until=clock()+30
                observe('account-recovered')
            return result
    client.api=api
    return True
