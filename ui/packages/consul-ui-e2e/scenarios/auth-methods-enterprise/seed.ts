/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { generateKeyPairSync } from 'node:crypto';
import type { ConsulClient } from '../../lib/consul-client.ts';

const MANAGEMENT_TOKEN = '1234';

/**
 * Seeds three JWT auth methods that validate against a static public key, so
 * no identity provider is needed:
 *
 *   - `ns-rules-jwt`  (default namespace) — two namespace rules, the first
 *     matching one wins: team == "billing" -> billing, then a catch-all ->
 *     engineering.
 *   - `no-rules-jwt`  (default namespace) — no namespace rules, so the tab
 *     shows its empty state.
 *   - `eng-jwt`       (namespace `engineering`) — a namespace-scoped method;
 *     Consul only allows namespace rules on methods in the default namespace.
 */
export async function seed(consul: ConsulClient): Promise<void> {
  consul.useToken(MANAGEMENT_TOKEN);

  await consul.createNamespace({ Name: 'billing', Description: 'Billing and payments team workloads' });
  await consul.createNamespace({ Name: 'engineering', Description: 'Engineering team workloads' });

  const { publicKey } = generateKeyPairSync('rsa', { modulusLength: 2048 });
  const pem = publicKey.export({ type: 'spki', format: 'pem' }).toString();

  await consul.registerAuthMethod({
    Name: 'ns-rules-jwt',
    Type: 'jwt',
    Description: 'JWT method that routes tokens to a namespace by claim.',
    Config: { JWTValidationPubKeys: [pem], BoundIssuer: 'e2e-issuer', ClaimMappings: { team: 'team' } },
    NamespaceRules: [
      { Selector: 'value.team == "billing"', BindNamespace: 'billing' },
      { Selector: '', BindNamespace: 'engineering' },
    ],
  });

  await consul.registerAuthMethod({
    Name: 'no-rules-jwt',
    Type: 'jwt',
    Description: 'JWT method without namespace rules.',
    Config: { JWTValidationPubKeys: [pem], BoundIssuer: 'e2e-issuer' },
  });

  await consul.registerAuthMethod({
    Name: 'eng-jwt',
    Type: 'jwt',
    Description: 'JWT method scoped to the engineering namespace.',
    Namespace: 'engineering',
    Config: { JWTValidationPubKeys: [pem], BoundIssuer: 'e2e-issuer' },
  });

  const methods = (await consul.authMethods('*')).map((m) => m.Name);
  for (const name of ['ns-rules-jwt', 'no-rules-jwt', 'eng-jwt']) {
    if (!methods.includes(name)) {
      throw new Error(`"${name}" auth method missing — found: ${methods.join(', ')}`);
    }
  }
}
