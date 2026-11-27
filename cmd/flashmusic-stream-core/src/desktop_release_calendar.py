"""Independent read-only public release calendar. Never subscribes to a series."""
import base64,hashlib,struct,sys,time
from datetime import datetime
from pathlib import Path
from urllib.parse import parse_qsl,urlsplit,urlencode,quote
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_guest_search as guest
PATH='/reading/user/subscribe/list/v1/'

def valid_date(value):
    if not isinstance(value,str) or len(value)!=8 or not value.isascii() or not value.isdigit():raise ValueError('invalid-date')
    datetime.strptime(value,'%Y%m%d');return value

def prepare(context,date='',offset=0,session='',now_ms=None):
    from phone_account_signing import passport_components
    from phone_account_medusa import medusa,VERSION
    from phone_account_medusa_digest import selector
    if date:valid_date(date)
    if type(offset) is not int or not 0<=offset<=2000 or not isinstance(session,str) or len(session)>512 or any(ord(c)<32 for c in session):raise ValueError('invalid-cursor')
    now=int(time.time()*1000) if now_ms is None else now_ms
    baseline,headers=guest.prepare(context,'calendar',0,'short',now)
    common=dict(parse_qsl(urlsplit(baseline).query,keep_blank_values=True))
    fields={'active_panel':'5','gender_type':'2','tab_type':'5','tab_style':'2','need_calendar_schema':'true','order_experiment':'descend','offset':str(offset),
        'session_id':session,'version':'0','filter_type':'gender','subscribe_list_opt':'0','user_is_login':'0'}
    if date:fields['target_date']=date
    pairs=[(k,common[k]) for k in guest.FIELDS]+list(fields.items())
    for delta in range(256):
        ticket=now+delta;seconds=ticket//1000
        encoded=urlencode(pairs+[('ts',str(seconds)),('_rticket',str(ticket))],quote_via=quote,safe="-_.!~*'()").encode()
        if (selector(hashlib.new('sm3',encoded).digest(),bytes(16),seconds)&15)%3==2:break
    else:raise ValueError('signature-unavailable')
    headers.update(passport_components(encoded,b'',seconds))
    raw=base64.b64decode(medusa(encoded,b'',seconds,common['device_id']),validate=True);mask=struct.pack('<I',seconds)*5
    if bytes(a^b for a,b in zip(raw[:20],mask))!=VERSION:raise ValueError('unknown-frame')
    frame=bytes.fromhex('03000000f7e85ffad7d7dc3bd62ac87057cf6118')
    headers['X-Medusa']=base64.b64encode(bytes(a^b for a,b in zip(frame,mask))+raw[20:]).decode()
    headers['X-SS-REQ-TICKET']=str(ticket);headers['X-Reading-Request']=str(ticket)+'-'+headers['X-Reading-Request'].split('-',1)[1]
    return 'https://'+guest.HOST+PATH+'?'+encoded.decode(),headers

def parse(root,requested_date='',offset=0):
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('calendar-rejected')
    data=root.get('data')
    if not isinstance(data,dict):raise ValueError('invalid-calendar')
    rows=data.get('subscribe_items');schema=data.get('calendar_schema');more=data.get('has_more');nxt=data.get('next_offset',offset)
    if not isinstance(rows,list) or len(rows)>200 or type(more) is not bool or not isinstance(schema,dict):raise ValueError('invalid-calendar')
    dates=schema.get('date_list');date=requested_date or schema.get('default_date')
    valid_date(date)
    if not isinstance(dates,list) or not dates or len(dates)>62:raise ValueError('invalid-calendar-dates')
    dates=list(dict.fromkeys(valid_date(x) for x in dates))
    if date not in dates:raise ValueError('date-outside-calendar')
    session=data.get('session_id','')
    if not isinstance(session,str) or len(session)>512 or any(ord(c)<32 for c in session):raise ValueError('invalid-session')
    if more and (type(nxt) is not int or not offset<nxt<=2000):raise ValueError('invalid-calendar-continuation')
    items={}
    for row in rows:
        if not isinstance(row,dict) or type(row.get('is_online')) is not bool:continue
        detail=row.get('subscribe_data');detail=detail if isinstance(detail,dict) else {}
        identity=str(detail.get('series_id') or row.get('item_id') or '')
        title=detail.get('title') or row.get('name')
        if not identity.isascii() or not identity.isdecimal() or not 8<=len(identity)<=24 or not isinstance(title,str) or not title.strip() or len(title)>300:continue
        def text(value,limit):return value[:limit] if isinstance(value,str) else ''
        count=detail.get('episode_cnt',0);count=count if type(count) is int and 0<=count<=100000 else 0
        items[identity]={'series':{'seriesId':identity,'title':title.strip(),'intro':text(detail.get('video_desc') or row.get('item_desc'),4000),
            'cover':text(detail.get('cover') or row.get('cover'),8192),'episodeCount':count,'webAccessibleEpisodes':0,'actors':[],'tags':[],'source':'novelfm'},
            'online':row['is_online'],'note':text(row.get('sub_info') or row.get('expected_rec_text'),200)}
        reservation_id=str(row.get('item_id') or '')
        if reservation_id.isascii() and reservation_id.isdecimal() and 8<=len(reservation_id)<=19 and not reservation_id.startswith('0') and int(reservation_id)<=9223372036854775807:
            items[identity]['reservationId']=reservation_id
    if rows and not items:raise ValueError('unrecognized-calendar-items')
    if more and not items:raise ValueError('empty-calendar-continuation')
    return {'date':date,'dates':dates,'items':list(items.values()),'hasMore':more,'nextOffset':nxt if more else offset,'session':session}

def calendar(context,date='',offset=0,session=''):
    url,headers=prepare(context,date,offset,session)
    return parse(guest.read_response(url,headers),date,offset)

if __name__=='__main__':
    try:guest.worker(lambda ctx,args:calendar(ctx,args.get('date',''),args.get('offset',0),args.get('session','')))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"calendar-unavailable"}')
