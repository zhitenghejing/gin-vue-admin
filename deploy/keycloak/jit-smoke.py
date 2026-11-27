#!/usr/bin/env python3
"""Verify first-login mapping using an account created only in Keycloak."""
import argparse
import html
import http.cookiejar
import json
from pathlib import Path
import re
import secrets
import urllib.error
import urllib.parse
import urllib.request
import yaml

parser=argparse.ArgumentParser()
parser.add_argument('--proxy',default='')
args=parser.parse_args()
local=Path(__file__).resolve().parent/'.local'
config=yaml.safe_load((local/'backend.yaml').read_text())['identity']
issuer=config['issuer']
origin=urllib.parse.urlunsplit((*urllib.parse.urlsplit(config['frontend-url'])[:2],'','',''))
admin_base=issuer.replace('/realms/','/admin/realms/',1)
network=urllib.request.ProxyHandler({'http':args.proxy}) if args.proxy else urllib.request.ProxyHandler({})
transport=urllib.request.build_opener(network)


def call(opener,url,data=None,headers=None,method=None):
    headers=dict(headers or {})
    if isinstance(data,dict):
        data=json.dumps(data).encode();headers['Content-Type']='application/json'
    with opener.open(urllib.request.Request(url,data=data,headers=headers,method=method),timeout=20) as response:
        body=response.read()
        return response, json.loads(body) if body and response.headers.get_content_type()=='application/json' else body.decode()


form=urllib.parse.urlencode({'grant_type':'client_credentials','client_id':config['service-client-id'],'client_secret':config['service-client-secret']}).encode()
_,result=call(transport,issuer+'/protocol/openid-connect/token',form,{'Content-Type':'application/x-www-form-urlencoded'})
service_headers={'Authorization':'Bearer '+result['access_token']}
username='jit-smoke-'+secrets.token_hex(4)
password=secrets.token_urlsafe(24)
response,_=call(transport,admin_base+'/users',{
    'username':username,'enabled':True,'firstName':'First Login','lastName':'Smoke',
    'email':username+'@example.invalid','emailVerified':True,
    'credentials':[{'type':'password','value':password,'temporary':False}],
},service_headers,'POST')
subject=urllib.parse.urlsplit(response.headers['Location']).path.rsplit('/',1)[-1]


class LoopbackCookies(http.cookiejar.DefaultCookiePolicy):
    def return_ok_secure(self,cookie,request):
        if urllib.parse.urlsplit(request.full_url).hostname in ('localhost','127.0.0.1','::1'):return True
        return super().return_ok_secure(cookie,request)


def login():
    cookies=http.cookiejar.CookieJar(LoopbackCookies())
    browser=urllib.request.build_opener(network,urllib.request.HTTPCookieProcessor(cookies))
    _,page=call(browser,origin+'/api/admin/auth/login')
    action=re.search(r'<form[^>]+action="([^"]+)"',page)
    assert action,'login form missing'
    data=urllib.parse.urlencode({'username':username,'password':password,'credentialId':''}).encode()
    call(browser,html.unescape(action.group(1)),data,{'Content-Type':'application/x-www-form-urlencoded'})
    _,result=call(browser,origin+'/api/admin/auth/refresh',{}, {'Origin':origin})
    assert result['code']==0,'first-login token missing'
    return browser,result['data']


def logout(browser,auth):
    _,result=call(browser,origin+'/api/admin/auth/logout',{},auth)
    assert result['code']==0
    if result['data'].get('logoutUrl'):call(browser,result['data']['logoutUrl'])


try:
    browser,first=login()
    user=first['user']
    assert user['userName']==username
    assert user['authorityId']==config['default-authority-id']
    assert user['authority']['defaultRouter']=='identityWelcome'
    assert len(user['authorities'])==1
    auth={'x-token':first['token']}
    _,result=call(browser,origin+'/api/user/getUserInfo',headers=auth)
    assert result['code']==0
    _,result=call(browser,origin+'/api/menu/getMenu',{},auth)
    assert result['code']==0
    assert [menu['name'] for menu in result['data']['menus']]==['identityWelcome']
    for endpoint in ['/user/getUserList','/api/getAllApis']:
        _,result=call(browser,origin+'/api'+endpoint,{'page':1,'pageSize':10},auth)
        assert result['code']!=0 and result['msg']=='权限不足','new identity unexpectedly has management access'
    _,result=call(browser,origin+'/api/user/setUserAuthority',{'authorityId':888},auth)
    assert result['code']!=0 and result['msg']=='该用户无此角色','new identity switched into an unassigned role'
    logout(browser,auth)
    browser,second=login()
    assert second['user']['ID']==user['ID'],'repeat login created a duplicate platform user'
    logout(browser,{'x-token':second['token']})
    print('PASS: Keycloak-only account -> first-login local user/mapping -> minimal welcome/profile access -> management denial -> repeat-login reuse.')
finally:
    call(transport,admin_base+'/users/'+subject,{'enabled':False},service_headers,'PUT')
