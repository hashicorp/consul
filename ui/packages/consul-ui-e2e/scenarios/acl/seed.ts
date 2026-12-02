/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { ConsulClient } from '../../lib/consul-client.ts';

/**
 * Seeds the ACL pages (`/ui/dc1/acls/{tokens,policies,roles}`) on an agent with
 * ACLs enabled and `default_policy = "allow"`. `acl:read` and `acl:write` are
 * never covered by that default, so every page here needs a token: specs log in
 * with `MANAGEMENT_TOKEN` (the agent's `initial_management` value, set in
 * `docker-compose.yml` and `local.sh`) or with `READ_ONLY_SECRET`.
 *
 * Specs import the constants below so they never drift from what's seeded.
 */
export const MANAGEMENT_TOKEN = '1234';

/** SecretID of the seeded token that can read ACLs but not change them. */
export const READ_ONLY_SECRET = '5a1d0001-0000-4000-8000-000000000001';

export const POLICIES = {
  aclReader: { Name: 'acl-reader', Description: 'Read-only access to ACLs', Rules: 'acl = "read"' },
  kvReader: {
    Name: 'kv-reader',
    Description: 'Read access to the whole KV store',
    Rules: 'key_prefix "" { policy = "read" }',
  },
  serviceWriter: {
    Name: 'service-writer',
    Description: 'Register and change services',
    Rules: 'service_prefix "" { policy = "write" }',
  },
};

export const ROLES = {
  appOperators: { Name: 'app-operators', Description: 'Operate application services' },
  aclAuditors: { Name: 'acl-auditors', Description: 'Audit ACL configuration' },
};

export const TOKENS = {
  readOnly: { Description: 'Read-only ACL token' },
  operator: { Description: 'Application operator token' },
};

export async function seed(consul: ConsulClient): Promise<void> {
  consul.useToken(MANAGEMENT_TOKEN);

  const policyIds: Record<string, string> = {};
  for (const [key, policy] of Object.entries(POLICIES)) {
    policyIds[key] = (await consul.createPolicy(policy)).ID;
  }

  const appOperators = await consul.createRole({
    ...ROLES.appOperators,
    Policies: [{ ID: policyIds.serviceWriter }, { ID: policyIds.kvReader }],
  });
  await consul.createRole({ ...ROLES.aclAuditors, Policies: [{ ID: policyIds.aclReader }] });

  // Can open every ACL page, but has no `acl:write`: the UI hides create,
  // edit and delete for this token.
  await consul.createToken({
    ...TOKENS.readOnly,
    SecretID: READ_ONLY_SECRET,
    Policies: [{ ID: policyIds.aclReader }],
  });
  await consul.createToken({ ...TOKENS.operator, Roles: [{ ID: appOperators.ID }] });

  // Cheap assertion: everything landed, and the read-only token really is.
  const [policies, roles, tokens] = await Promise.all([consul.policies(), consul.roles(), consul.tokens()]);
  const missing = [
    ...Object.values(POLICIES).filter((p) => !policies.some((x) => x.Name === p.Name)).map((p) => `policy ${p.Name}`),
    ...Object.values(ROLES).filter((r) => !roles.some((x) => x.Name === r.Name)).map((r) => `role ${r.Name}`),
    ...Object.values(TOKENS)
      .filter((t) => !tokens.some((x) => x.Description === t.Description))
      .map((t) => `token ${t.Description}`),
  ];
  if (missing.length > 0) {
    throw new Error(`expected ACL entries not found after seeding: ${missing.join(', ')}`);
  }

  const readOnly = new ConsulClient(consul.addr);
  readOnly.useToken(READ_ONLY_SECRET);
  await readOnly.policies();
  const denied = await readOnly.createPolicy({ Name: 'should-be-denied', Rules: '' }).then(
    () => false,
    () => true,
  );
  if (!denied) throw new Error('the read-only token was able to create a policy');
}
