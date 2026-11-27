"""Bounded text snapshots owned by an offline episode; reads never use network."""
import json
import math
import os
from pathlib import Path
import re
import time
from desktop_resource import ResourceError, atomic_json, check_path

LIMIT=1024*1024
TOTAL_LIMIT=64*1024*1024
COUNTS={'comments':200,'danmaku':1000}

def duration_seconds(path):
    """Reuse the completed local video's header; no episode lookup or download."""
    try:
        check_path(Path(path))
        if not Path(path).is_file():return 0
        import av
        with av.open(str(path)) as media:
            seconds=media.duration/av.time_base if media.duration else 0
            return max(1,int(seconds)) if math.isfinite(seconds) and 0<seconds<=86400 else 0
    except Exception:return 0

def path_for(root, series, episode):
    if not isinstance(series,str) or not re.fullmatch(r'[0-9]{8,24}',series) or type(episode) is not int or not 1<=episode<=100000:
        raise ResourceError('Invalid offline social identity')
    path=Path(root)/f'{series}_{episode}.social.json'
    for p in (path,path.with_suffix('.json.tmp')):
        check_path(p)
        if p.exists() and p.stat().st_nlink!=1:raise ResourceError('Linked offline snapshot')
    return path

def clean_row(row):
    if not isinstance(row,dict):raise ValueError('Invalid social row')
    text=row.get('text','');author=row.get('author','观众');identity=row.get('id','')
    if not all(isinstance(x,str) for x in (text,author,identity)):raise ValueError('Invalid social text')
    if row.get('images'):text += '\n[图片未保存]'
    seconds=row.get('seconds',0);likes=row.get('likes',0)
    if type(seconds) not in (int,float) or not math.isfinite(seconds) or not 0<=seconds<=86400:raise ValueError('Invalid social time')
    if type(likes) is not int or not 0<=likes<=10**9:raise ValueError('Invalid social likes')
    if not identity or not text.strip():return None
    # Never persist remote image URLs, cookies, reply actions or arbitrary fields.
    return {'id':identity[:80],'text':text[:2048],'author':author[:80],'seconds':seconds,'likes':likes}

def snapshot(root,series,episode,video):
    p=path_for(root,series,episode)
    if not p.is_file() or p.stat().st_size>LIMIT:raise ResourceError('本集未保存弹幕和评论，请联网后在离线页补充保存。')
    try:
        value=json.loads(p.read_bytes())
        if value.get('schema')!=1 or value.get('seriesId')!=series or value.get('episode')!=episode or value.get('videoId')!=video:raise ValueError()
        for kind,limit in COUNTS.items():
            part=value['parts'][kind]
            if not isinstance(part,dict) or part.get('state') not in ('saved','partial','failed') or not isinstance(part.get('items'),list) or len(part['items'])>limit:raise ValueError()
            rows=[clean_row(row) for row in part['items']]
            if any(row is None for row in rows):raise ValueError()
            part['items']=rows
        if type(value.get('savedAt')) is not int:raise ValueError()
        return value
    except (ValueError,KeyError,TypeError,AttributeError):raise ResourceError('本集互动快照无法读取；离线视频仍可播放。') from None

def read(root,series,episode,video,kind,cursor=''):
    if kind not in COUNTS or not isinstance(cursor,str) or not re.fullmatch(r'[0-9]{0,4}',cursor):raise ResourceError('Invalid offline social query')
    value=snapshot(root,series,episode,video);part=value['parts'][kind];rows=part['items'];start=int(cursor or 0)
    if start>len(rows):raise ResourceError('Invalid offline page')
    end=len(rows) if kind=='danmaku' else min(start+20,len(rows))
    message='本机保存的文字快照；不含评论图片和楼中楼回复。'
    if part['state']=='partial':message='仅保存了部分文字内容；已保存部分可离线查看。'
    elif part['state']=='failed':message='本集这类互动内容未保存成功；视频仍可离线观看。'
    return {'items':rows[start:end],'cursor':str(end) if end<len(rows) else '', 'hasMore':end<len(rows),'total':len(rows),'offline':True,'savedAt':value['savedAt'],'snapshotState':part['state'],'message':message}

def capture(client,root,series,episode,video,*,paused=lambda:False,duration=0,fetch=None,clock=time.monotonic):
    from desktop_player_features import social_body,read_social,normalize_social
    p=path_for(root,series,episode)
    if not re.fullmatch(r'[0-9]{8,24}',str(video)):raise ResourceError('Invalid video')
    def provider(kind,cursor,timeout):
        return normalize_social(read_social(client,video,social_body(kind,series,video,cursor,duration),timeout=timeout),kind)
    fetch=fetch or provider;parts={};any_success=False
    for kind in ('danmaku','comments'):
        if kind=='danmaku' and (type(duration) not in (int,float) or not math.isfinite(duration) or not 0<duration<=86400):
            parts[kind]={'state':'failed','items':[]};continue
        rows={};cursor='';seen=set();state='partial';deadline=clock()+10
        for _ in range(10):
            remaining=deadline-clock()
            if paused() or remaining<=0:break
            try:
                page=fetch(kind,cursor,min(6,remaining))
                if not isinstance(page,dict) or not isinstance(page.get('items'),list) or type(page.get('hasMore')) is not bool:raise ValueError()
                truncated=len(page['items'])>200
                added=[clean_row(row) for row in page['items'][:200]]
                for row in added:
                    if not row:continue
                    if row['id'] in rows or len(rows)<COUNTS[kind]:rows[row['id']]=row
                    else:truncated=True
                any_success=True
                if truncated:break
                if not page['hasMore']:state='saved';break
                next_cursor=page.get('cursor')
                if len(rows)>=COUNTS[kind] or not isinstance(next_cursor,str) or not next_cursor or len(next_cursor)>512 or next_cursor in seen or next_cursor==cursor:break
                seen.add(cursor);cursor=next_cursor
            except Exception:
                state='partial' if rows else 'failed';break
        parts[kind]={'state':state,'items':sorted(rows.values(),key=lambda x:x['seconds']) if kind=='danmaku' else list(rows.values())}
    if not any_success:raise ResourceError('附加内容未保存，视频文件保持原样。')
    value={'schema':1,'seriesId':series,'episode':episode,'videoId':video,'savedAt':int(time.time()*1000),'parts':parts}
    # Keep the file bound even if many large comments are returned.
    while len(json.dumps(value,ensure_ascii=False,separators=(',',':')).encode())>LIMIT:
        part=max(parts.values(),key=lambda x:len(x['items']))
        if not part['items']:raise ResourceError('Offline snapshot too large')
        part['items'].pop();part['state']='partial'
    raw_size=len(json.dumps(value,ensure_ascii=False,separators=(',',':')).encode())
    occupied=sum(x.stat().st_size for x in Path(root).glob('*.social.json') if x!=p and x.is_file())
    if occupied+raw_size>TOTAL_LIMIT:raise ResourceError('离线互动快照已达到容量上限，视频已保留。')
    tmp=p.with_suffix('.json.tmp')
    try:atomic_json(p,value)
    finally:
        if tmp.exists() and not tmp.is_symlink() and tmp.is_file():tmp.unlink()
    return {'state':'saved' if all(x['state']=='saved' for x in parts.values()) else 'partial','comments':len(parts['comments']['items']),'danmaku':len(parts['danmaku']['items']),'savedAt':value['savedAt']}
