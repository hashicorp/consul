// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: BUSL-1.1

package structs

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-multierror"

	"github.com/hashicorp/consul/acl"
)

// ForwardedClientCertConfig lets a service accept the client certificate
// information an API gateway reports about its own external clients (GEP-91).
//
// An API gateway with an AllowInsecureFallback listener sets the
// x-consul-client-cert-* request headers from the TLS handshake with its
// client. By default every sidecar removes those headers, because any mesh
// workload could otherwise send them. A service lists here the gateways whose
// headers its sidecar passes to the application. Requests from every other
// caller still have them removed.
type ForwardedClientCertConfig struct {
	// TrustedSources are the API gateways whose x-consul-client-cert-* headers
	// are passed to the application. Empty means no gateway is trusted, which
	// is the default.
	TrustedSources []ForwardedClientCertSource `json:",omitempty" alias:"trusted_sources"`
}

// ForwardedClientCertSource identifies a trusted API gateway by service name.
type ForwardedClientCertSource struct {
	// Name is the service name of the API gateway.
	Name string
	// acl.EnterpriseMeta carries the namespace and partition of the gateway. It
	// defaults to those of the service the setting belongs to.
	acl.EnterpriseMeta `hcl:",squash" mapstructure:",squash"`
}

func (c *ForwardedClientCertConfig) IsZero() bool {
	return c == nil || len(c.TrustedSources) == 0
}

// Clone returns a copy that shares no memory with c.
func (c *ForwardedClientCertConfig) Clone() *ForwardedClientCertConfig {
	if c == nil {
		return nil
	}
	out := &ForwardedClientCertConfig{}
	if c.TrustedSources != nil {
		out.TrustedSources = make([]ForwardedClientCertSource, len(c.TrustedSources))
		copy(out.TrustedSources, c.TrustedSources)
	}
	return out
}

// Validate rejects entries that cannot name a gateway and duplicates.
func (c *ForwardedClientCertConfig) Validate() error {
	if c == nil {
		return nil
	}
	var err error
	seen := make(map[string]struct{}, len(c.TrustedSources))
	for i, src := range c.TrustedSources {
		if strings.TrimSpace(src.Name) == "" {
			err = multierror.Append(err, fmt.Errorf("ForwardedClientCert.TrustedSources[%d]: Name is required", i))
			continue
		}
		if src.Name == WildcardSpecifier {
			err = multierror.Append(err, fmt.Errorf("ForwardedClientCert.TrustedSources[%d]: a wildcard is not allowed, name each trusted gateway", i))
			continue
		}
		key := src.sourceKey()
		if _, dup := seen[key]; dup {
			err = multierror.Append(err, fmt.Errorf("ForwardedClientCert.TrustedSources[%d]: duplicate source %q", i, key))
			continue
		}
		seen[key] = struct{}{}
	}
	return err
}

// Normalize fills in the namespace and partition a source leaves empty from
// the service the setting belongs to, and returns a copy.
func (c *ForwardedClientCertConfig) Normalize(owner *acl.EnterpriseMeta) *ForwardedClientCertConfig {
	if c == nil || owner == nil {
		return c.Clone()
	}
	out := &ForwardedClientCertConfig{TrustedSources: make([]ForwardedClientCertSource, len(c.TrustedSources))}
	for i, src := range c.TrustedSources {
		src.Name = strings.TrimSpace(src.Name)
		src.EnterpriseMeta.Merge(owner)
		src.EnterpriseMeta.Normalize()
		out.TrustedSources[i] = src
	}
	return out
}

func (s ForwardedClientCertSource) sourceKey() string {
	return fmt.Sprintf("%s/%s/%s", s.PartitionOrDefault(), s.NamespaceOrDefault(), s.Name)
}
