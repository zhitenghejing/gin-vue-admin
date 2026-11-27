#!/usr/bin/env python3
"""Check that the browser login form is reachable through the user's HTTP proxy."""
import argparse
import html
import re
import http.cookiejar
import urllib.error
import urllib.parse
import urllib.request

parser=argparse.ArgumentParser()
parser.add_argument('--origin',default='http://192.168.0.152:18081')
parser.add_argument('--proxy',default='http://127.0.0.1:7897')
args=parser.parse_args()
class RedirectCapture(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args):return None
capture=urllib.request.build_opener(urllib.request.ProxyHandler({}),RedirectCapture())
try:
    capture.open(args.origin+'/api/admin/auth/login',timeout=10)
    raise AssertionError('login entry must redirect')
except urllib.error.HTTPError as error:
    assert error.code==302, 'login entry HTTP '+str(error.code)
    target=error.headers['Location']
proxy=urllib.request.ProxyHandler({'http':args.proxy}) if args.proxy else urllib.request.ProxyHandler({})
browser=urllib.request.build_opener(proxy,urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
try:
    with browser.open(target,timeout=15) as response:
        page=response.read().decode()
        assert response.status==200 and 'kc-form-login' in page, 'login form missing'
except urllib.error.HTTPError as error:
    raise SystemExit('FAIL: proxied authorization HTTP '+str(error.code))
assets=re.findall(r'(?:src|href)="([^"]*/resources/[^"?]+(?:\?[^" ]*)?)"',page)
assert assets, "login page has no Keycloak static resources"
for asset in set(assets):
    asset=urllib.parse.urljoin(target,html.unescape(asset))
    assert urllib.parse.urlsplit(asset).netloc==urllib.parse.urlsplit(args.origin).netloc, 'asset escaped the single origin'
    with browser.open(asset,timeout=10) as response:assert response.status==200
print('PASS: browser authorization form through proxy; target origin '+urllib.parse.urlunsplit((*urllib.parse.urlsplit(target)[:2],'','','')))
