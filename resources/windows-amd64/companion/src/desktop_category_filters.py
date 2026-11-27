"""Public series filters with native-owned cursors. No account or state mutation."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_latest_releases as lists
KEYS=('category_dim_epoch','online_time','gender','category_dim_role','genre','creation_status','sort','category_dim_theme')

def body_for(genre,mode,selections=None,offset=0,session='',seen=None):
    if genre not in ('short_play','comic_series','ai_series') or mode not in ('panel','content'):raise ValueError('invalid-filter-mode')
    if type(offset) is not int or not 0<=offset<=2000 or not isinstance(session,str) or len(session)>512 or any(ord(x)<32 for x in session):raise ValueError('invalid-filter-cursor')
    selected={} if selections is None else selections
    if not isinstance(selected,dict) or set(selected)-set(KEYS):raise ValueError('invalid-filter-key')
    for key,values in selected.items():
        if not isinstance(values,list) or len(values)>5 or any(not isinstance(x,str) or not x or len(x)>100 or any(ord(c)<32 for c in x) for x in values):raise ValueError('invalid-filter-values')
    if selected.get('genre') not in (None,[],[genre]):raise ValueError('filter-genre-mismatch')
    ids=[] if seen is None else seen
    if not isinstance(ids,list) or len(ids)>2000 or any(not isinstance(x,str) or not x.isascii() or not x.isdecimal() or not 8<=len(x)<=24 for x in ids):raise ValueError('invalid-seen-series')
    scene='default' if genre=='short_play' else genre
    if mode=='panel':return {'req_scene':scene,'need_selector_panel':False,'req_type':'only_panel'}
    selected={key:list(selected.get(key,[])) for key in KEYS};selected['genre']=[genre]
    return {'req_scene':scene,'need_selector_panel':False,'req_type':'only_content','select_items':selected,'offset':offset,'limit':18,'session_id':session,'filter_ids':','.join(ids)}

def parse_panel(root):
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('filter-rejected')
    data=root.get('data');rows=data.get('selector_rows') if isinstance(data,dict) else None
    if not isinstance(rows,list) or not 1<=len(rows)<=30:raise ValueError('invalid-filter-panel')
    result=[];seen=set()
    for row in rows:
        if not isinstance(row,dict) or row.get('type') not in KEYS or row['type']=='genre':continue
        key=row['type'];name=row.get('row_name');options=row.get('items')
        if key in seen or not isinstance(name,str) or not name.strip() or len(name)>60 or not isinstance(options,list) or len(options)>200:raise ValueError('invalid-filter-row')
        seen.add(key);values={}
        for option in options:
            if not isinstance(option,dict):continue
            value=option.get('selector_item_id');label=option.get('show_name')
            if isinstance(value,int):value=str(value)
            if not isinstance(value,str) or not value or len(value)>100 or any(ord(c)<32 for c in value) or not isinstance(label,str) or not label.strip() or len(label)>60:continue
            values[value]={'value':value,'label':label}
        if values:result.append({'key':key,'label':name,'options':list(values.values())})
    if not result:raise ValueError('empty-filter-panel')
    return {'rows':result}

def parse_content(root,genre,offset):
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('filter-rejected')
    data=root.get('data');rows=data.get('video_data') if isinstance(data,dict) else None
    if not isinstance(rows,list):raise ValueError('invalid-filter-items')
    more=data.get('has_more');nxt=data.get('next_offset',offset);session=data.get('session_id','')
    if type(more) is not bool or (more and (type(nxt) is not int or not offset<nxt<=2000)) or not isinstance(session,str) or len(session)>512 or any(ord(c)<32 for c in session):raise ValueError('invalid-filter-continuation')
    items=lists.parse(root,genre) if rows else []
    for item in items:item.pop('hotText',None)
    if more and not items:raise ValueError('empty-filter-continuation')
    return {'items':items,'hasMore':more,'nextOffset':nxt if more else offset,'session':session}

def query(context,genre,mode,selections=None,offset=0,session='',seen=None):
    payload=body_for(genre,mode,selections,offset,session,seen)
    url,body,headers=lists.prepare_payload(context,payload)
    value=lists.read_payload(url,body,headers)
    return parse_panel(value) if mode=='panel' else parse_content(value,genre,offset)

if __name__=='__main__':
    try:lists.guest.worker(lambda context,args:query(context,args['genre'],args['mode'],args.get('selections'),args.get('offset',0),args.get('session',''),args.get('seen')))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"category-unavailable"}')
