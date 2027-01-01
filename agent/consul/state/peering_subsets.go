// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package state

import (
	"slices"

	"github.com/hashicorp/go-memdb"

	"github.com/hashicorp/consul/agent/structs"
)

// advertisedSubsetsTxn resolves the subsets an exported service asks to
// advertise against the service's service-resolver and returns the sorted,
// de-duplicated names that can be advertised.
//
// A name the resolver doesn't define is not advertised, and a resolver with a
// redirect advertises nothing because the redirect ignores its own subsets. The
// resolver is always added to the watch set so a later edit re-evaluates this.
func advertisedSubsetsTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	sn structs.ServiceName,
	requested []string,
) (uint64, []string, error) {
	if len(requested) == 0 {
		return 0, nil, nil
	}

	idx, entry, err := configEntryTxn(tx, ws, structs.ServiceResolver, sn.Name, &sn.EnterpriseMeta)
	if err != nil {
		return 0, nil, err
	}
	resolver, ok := entry.(*structs.ServiceResolverConfigEntry)
	if !ok || resolver == nil || resolver.Redirect != nil {
		return idx, nil, nil
	}

	var advertised []string
	for _, name := range requested {
		if name == structs.WildcardSpecifier {
			for defined := range resolver.Subsets {
				advertised = append(advertised, defined)
			}
			continue
		}
		if _, defined := resolver.Subsets[name]; defined {
			advertised = append(advertised, name)
		}
	}

	slices.Sort(advertised)
	return idx, slices.Compact(advertised), nil
}
