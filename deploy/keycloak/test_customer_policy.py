import unittest

from customer_policy import BUSINESS_ID_ATTRIBUTE, admin_url, bootstrap_profile, policy_changes


class CustomerPolicyTest(unittest.TestCase):
    def test_only_email_requirement_and_business_marker_change(self):
        profile = bootstrap_profile()
        attributes = {entry['name']: entry for entry in profile['attributes']}
        attributes['email']['required'] = {'roles': ['user']}
        attributes[BUSINESS_ID_ATTRIBUTE]['permissions']['edit'].append('user')
        profile['groups'].append({'name': 'another-group'})
        realm = {'verifyEmail': True, 'registrationEmailAsUsername': False, 'browserFlow': 'gva MFA'}
        actions = [
            {'alias': 'VERIFY_EMAIL', 'defaultAction': True, 'enabled': True},
            {'alias': 'UPDATE_EMAIL', 'defaultAction': False, 'enabled': True},
            {'alias': 'CONFIGURE_TOTP', 'defaultAction': True, 'enabled': True},
        ]
        existing = {'': realm, '/users/profile': profile, '/authentication/required-actions': actions}

        changes = dict(policy_changes(existing.__getitem__))

        self.assertEqual(changes[''], {'verifyEmail': False})
        self.assertEqual(changes['/authentication/required-actions/VERIFY_EMAIL'],
                         {'alias': 'VERIFY_EMAIL', 'defaultAction': False, 'enabled': True})
        updated = changes['/users/profile']
        changed_attributes = {entry['name']: entry for entry in updated['attributes']}
        self.assertNotIn('required', changed_attributes['email'])
        self.assertIn('required', attributes['email'])
        self.assertEqual(changed_attributes['firstName'], attributes['firstName'])
        self.assertEqual(changed_attributes['lastName'], attributes['lastName'])
        self.assertEqual(changed_attributes[BUSINESS_ID_ATTRIBUTE]['permissions'],
                         {'view': ['admin'], 'edit': ['admin']})
        self.assertEqual(updated['groups'], profile['groups'])
        self.assertEqual(len(changes), 3)

    def test_bootstrap_already_satisfies_policy(self):
        existing = {'': {'verifyEmail': False}, '/users/profile': bootstrap_profile(),
                    '/authentication/required-actions': [{'alias': 'VERIFY_PROFILE', 'defaultAction': True}]}
        self.assertEqual(policy_changes(existing.__getitem__), [])

    def test_email_as_username_incompatible_with_optional_email(self):
        with self.assertRaisesRegex(ValueError, 'email as username'):
            policy_changes(lambda _: {'registrationEmailAsUsername': True})

    def test_realm_admin_url_explicit(self):
        self.assertEqual(admin_url('https://auth.example/keycloak/realms/gva-local'),
                         'https://auth.example/keycloak/admin/realms/gva-local')
        for invalid in ('https://auth.example/realms/master', 'http://auth.example/realms/gva-local',
                        'https://admin@auth.example/realms/gva-local', 'https://auth.example/realms/gva-local?x=1'):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                admin_url(invalid)
