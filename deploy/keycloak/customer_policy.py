#!/usr/bin/env python3
"""Check or apply optional email for password-based customer onboarding."""
import argparse
import copy
import json
from pathlib import Path
import re
import sys
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlsplit, urlunsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


BUSINESS_ID_ATTRIBUTE = 'gva_business_user_id'
EMAIL_ACTIONS = {'VERIFY_EMAIL', 'UPDATE_EMAIL'}


def desired_profile(profile):
    target = copy.deepcopy(profile)
    attributes = target['attributes']
    email = next((attribute for attribute in attributes if attribute['name'] == 'email'), None)
    if email is None:
        raise ValueError('Keycloak profile has no email attribute')
    email.pop('required', None)
    owned = next((attribute for attribute in attributes if attribute['name'] == BUSINESS_ID_ATTRIBUTE), None)
    if owned is None:
        owned = {'name': BUSINESS_ID_ATTRIBUTE, 'validations': {'length': {'max': 80}}}
        attributes.append(owned)
    owned['permissions'] = {'view': ['admin'], 'edit': ['admin']}
    owned.pop('required', None)
    owned.pop('selector', None)
    return target


def bootstrap_profile():
    # Keycloak 26.8.2's built-in username/name validators and permissions.
    def field(name, validation):
        value = {
            'name': name, 'displayName': '${' + name + '}',
            'permissions': {'view': ['admin', 'user'], 'edit': ['admin', 'user']},
            'validations': validation,
        }
        if name in ('firstName', 'lastName'):
            value['required'] = {'roles': ['user']}
        return value

    name_validation = {'length': {'max': 255}, 'person-name-prohibited-characters': {}}
    return desired_profile({
        'attributes': [
            field('username', {'length': {'min': 3, 'max': 255}, 'username-prohibited-characters': {},
                               'up-username-not-idn-homograph': {}}),
            field('email', {'length': {'max': 255}, 'email': {}}),
            field('firstName', name_validation),
            field('lastName', name_validation),
        ],
        'groups': [{'name': 'user-metadata', 'displayHeader': 'User metadata',
                    'displayDescription': 'Attributes, which refer to user metadata'}],
    })


def policy_changes(read):
    realm = read('')
    if realm.get('registrationEmailAsUsername'):
        raise ValueError('Keycloak currently uses email as username; optional email requires separate usernames')
    changes = []
    profile_path = '/users/profile'
    current = read(profile_path)
    profile = desired_profile(current)
    if current != profile:
        changes.append((profile_path, profile))
    action_path = '/authentication/required-actions'
    for action in read(action_path):
        alias = action['alias']
        if action.get('defaultAction') and ({alias, action.get('providerId')} & EMAIL_ACTIONS):
            path = action_path + '/' + quote(alias, safe='')
            changes.append((path, {**action, 'defaultAction': False}))
    if realm.get('verifyEmail') is not False:
        changes.append(('', {'verifyEmail': False}))
    return changes


def admin_url(issuer):
    pieces = urlsplit(issuer.rstrip('/'))
    prefix, separator, realm = pieces.path.rpartition('/realms/')
    local = pieces.scheme == 'http' and pieces.hostname in {'127.0.0.1', '::1'}
    if ((pieces.scheme != 'https' and not local) or not pieces.hostname or pieces.username is not None
            or pieces.query or pieces.fragment or not separator or not re.fullmatch(r'[A-Za-z0-9_.-]+', realm)
            or realm in {'master', '.', '..'}):
        raise ValueError('provide a Keycloak realm issuer over HTTPS, or HTTP on a loopback test address')
    return urlunsplit((pieces.scheme, pieces.netloc, prefix + '/admin/realms/' + realm, '', ''))


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, new_url):
        return None


def run(issuer, token, apply):
    endpoint = admin_url(issuer)
    if not re.fullmatch(r'[A-Za-z0-9._-]+', token):
        raise ValueError('provide a valid Keycloak admin bearer token')
    opener = build_opener(NoRedirect())

    def request(path, data=None):
        body = json.dumps(data).encode() if data is not None else None
        method = 'PUT' if body is not None else 'GET'
        headers = {'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'}
        try:
            with opener.open(Request(endpoint + path, body, headers, method=method), timeout=10) as response:
                return json.load(response) if method == 'GET' else None
        except HTTPError as error:
            raise ValueError(f'Keycloak {method} {path or "realm"} returned HTTP {error.code}') from None
        except URLError:
            raise ValueError(f'Keycloak {method} {path or "realm"} could not be reached') from None

    changes = policy_changes(request)
    if apply and changes:
        for path, value in changes:
            request(path, value)
        changes = policy_changes(request)
    print(json.dumps({'ready': not changes, 'pending': [path or 'realm' for path, _ in changes]}))
    return 0 if not changes else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--issuer', required=True)
    parser.add_argument('--token-file', type=Path, help='admin bearer token file (defaults to stdin)')
    parser.add_argument('--apply', action='store_true', help='write the policy and verify it (defaults to check only)')
    args = parser.parse_args()
    token = (args.token_file.read_text() if args.token_file else sys.stdin.read()).strip()
    return run(args.issuer, token, args.apply)


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (KeyError, OSError, ValueError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
