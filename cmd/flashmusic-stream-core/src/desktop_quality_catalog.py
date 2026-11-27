"""Bounded quality labels observed from real media responses; no URLs or keys."""
from collections import OrderedDict
import json
import os
from pathlib import Path
import re
import threading
import time

LIMIT = 64
TTL = 24 * 60 * 60
POLICY = "desktop-codec-compatible-v1"


def valid_rows(rows):
    if not isinstance(rows,list) or not 0 < len(rows) <= 32: return []
    result=[]
    for row in rows:
        if not isinstance(row,dict) or not re.fullmatch(r'[a-z0-9_-]{1,32}',str(row.get('id',''))): return []
        if any(type(row.get(k)) is not int or not 0 < row[k] <= 16384 for k in ('width','height')): return []
        size=row.get('bytes',0)
        if type(size) is not int or not 0 <= size <= 10**10: return []
        result.append({k:row[k] for k in ('id','width','height')} | {'bytes':size})
    return result


class QualityCatalog:
    def __init__(self, directory=None, clock=time.time):
        self.path=Path(directory)/'quality-catalog.json' if directory else None
        self.clock=clock;self.rows=OrderedDict();self.lock=threading.Lock()
        try:
            if self.path and not self.path.is_symlink() and self.path.stat().st_size <= 512*1024:
                value=json.loads(self.path.read_text(encoding='utf-8'))
                if not isinstance(value,dict) or value.get('policy') != POLICY:return
                entries=value.get('items')
                if not isinstance(entries,dict):return
                for video,entry in list(entries.items())[-LIMIT:]:
                    if not re.fullmatch(r'[0-9]{8,24}',video) or not isinstance(entry,dict):continue
                    age=self.clock()-entry.get('at',0);rows=valid_rows(entry.get('rows'))
                    if rows and 0<=age<TTL:self.rows[video]={'at':entry['at'],'rows':rows}
        except (OSError,ValueError,TypeError):pass

    def get(self, video):
        with self.lock:
            entry=self.rows.get(str(video))
            if not entry or not 0 <= self.clock()-entry['at'] < TTL:return None
            self.rows.move_to_end(str(video))
            return [dict(row) for row in entry['rows']]

    def observe(self, video, rows):
        rows=valid_rows(rows)
        if not rows or not re.fullmatch(r'[0-9]{8,24}',str(video)):return
        with self.lock:
            self.rows[str(video)]={'at':self.clock(),'rows':rows};self.rows.move_to_end(str(video))
            while len(self.rows)>LIMIT:self.rows.popitem(last=False)
            if not self.path:return
            temporary=self.path.with_suffix('.tmp')
            if self.path.is_symlink() or temporary.is_symlink():return
            created=False
            try:
                raw=json.dumps({'policy':POLICY,'items':self.rows},separators=(',',':'))
                with temporary.open('w',encoding='utf-8') as stream:
                    created=True
                    stream.write(raw);stream.flush();os.fsync(stream.fileno())
                os.replace(temporary,self.path)
            except OSError:pass  # A full disk must never interrupt playback.
            finally:
                try:
                    if created:temporary.unlink(missing_ok=True)
                except OSError:pass


def safe_failure(error):
    """Exception categories and numeric OS codes only, never request/URL text."""
    pending=[error];seen=set();kinds=[];codes=[]
    while pending and len(seen)<8:
        item=pending.pop(0)
        if not isinstance(item,BaseException) or id(item) in seen:continue
        seen.add(id(item));name=type(item).__name__
        if re.fullmatch(r'[A-Za-z0-9_]{1,64}',name):kinds.append(name)
        code=getattr(item,'errno',None)
        if type(code) is int:codes.append(code)
        pending.extend([item.__cause__,item.__context__,*item.args])
    return {'exceptionTypes':list(dict.fromkeys(kinds)),'osCodes':list(dict.fromkeys(codes))}
