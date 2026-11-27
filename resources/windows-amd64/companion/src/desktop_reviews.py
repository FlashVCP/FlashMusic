"""Independent whole-series review read contract. Guest metadata only."""
import re


def review_body(series, cursor='', parent=''):
    if not re.fullmatch(r'[0-9]{8,24}',series) or not isinstance(cursor,str) or len(cursor)>512:
        raise ValueError('Invalid series review request')
    if parent and not re.fullmatch(r'[0-9]{5,30}',parent):raise ValueError('Invalid review parent')
    body={'aid':8662,'comment_source':501 if parent else 1,'comment_type':2,
          'server_channel':34,'group_id':series,'group_type':1,'count':10,'cursor':cursor,
          'business_param':{'book_id':series,'need_count':True},'compliance_status':0}
    if parent:
        body['comment_id']=parent;body['business_param']['real_level']=2
    else:body['sort']=1;body['business_param']['req_type']=0
    return body
