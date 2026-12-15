// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package structs

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExportedServicesConfigEntry(t *testing.T) {
	cases := map[string]configEntryTestcase{
		"validate: empty service name": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "",
					},
				},
			},
			validateErr: `service name cannot be empty`,
		},
		"validate: empty consumer list": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "web",
					},
				},
			},
			validateErr: `must have at least one consumer`,
		},
		"validate: no wildcard in consumer partition": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "api",
						Consumers: []ServiceConsumer{
							{
								Partition: "foo",
							},
						},
					},
					{
						Name: "web",
						Consumers: []ServiceConsumer{
							{
								Partition: "*",
							},
						},
					},
				},
			},
			validateErr: `Services[1].Consumers[0]: exporting to all partitions (wildcard) is not supported`,
		},
		"validate: no wildcard in consumer peername": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "web",
						Consumers: []ServiceConsumer{
							{
								Peer: "foo",
							},
							{
								Peer: "*",
							},
						},
					},
				},
			},
			validateErr: `Services[0].Consumers[1]: exporting to all peers (wildcard) is not supported`,
		},
		"validate: cannot specify consumer with partition and peername": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "web",
						Consumers: []ServiceConsumer{
							{
								Partition: "foo",
								Peer:      "bar",
							},
						},
					},
				},
			},
			validateErr: `Services[0].Consumers[0]: must define at most one of Peer, Partition, or SamenessGroup`,
		},
		"validate: named subsets": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("v1", "v2"),
					},
				},
			},
		},
		"validate: wildcard subset": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("*"),
					},
				},
			},
		},
		"validate: wildcard subset must be the only entry": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("v1", "*"),
					},
				},
			},
			validateErr: `Services[0]: Subsets[1]: "*" must be the only entry`,
		},
		"validate: invalid subset name": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("Not_Valid"),
					},
				},
			},
			validateErr: `Services[0]: Subsets[0]: "Not_Valid" is invalid`,
		},
		"validate: subsets not allowed on wildcard service": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "*",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("v1"),
					},
				},
			},
			validateErr: `Services[0]: Subsets cannot be set on a wildcard service`,
		},
		"validate: empty subset name": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets(""),
					},
				},
			},
			validateErr: `Services[0]: Subsets[0]: Name cannot be empty`,
		},
		"validate: duplicate subset name": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   subsets("v1", "v1"),
					},
				},
			},
			validateErr: `Services[0]: Subsets[1]: "v1" is listed more than once`,
		},
		"validate: too many subsets": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Consumers: []ServiceConsumer{{Peer: "bar"}},
						Subsets:   manySubsets(maxExportedSubsets + 1),
					},
				},
			},
			validateErr: `Services[0]: Subsets must contain at most 64 entries`,
		},
	}

	testConfigEntryNormalizeAndValidate(t, cases)
}

func subsets(names ...string) []ExportedServiceSubset {
	out := make([]ExportedServiceSubset, len(names))
	for i, n := range names {
		out[i] = ExportedServiceSubset{Name: n}
	}
	return out
}

func manySubsets(n int) []ExportedServiceSubset {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("v%d", i)
	}
	return subsets(names...)
}

func TestExportedServicesConfigEntry_UsesPeeringSubsets(t *testing.T) {
	require.False(t, (&ExportedServicesConfigEntry{}).UsesPeeringSubsets())
	require.False(t, (&ExportedServicesConfigEntry{
		Services: []ExportedService{{Name: "web"}},
	}).UsesPeeringSubsets())
	require.True(t, (&ExportedServicesConfigEntry{
		Services: []ExportedService{{Name: "api"}, {Name: "web", Subsets: subsets("v1")}},
	}).UsesPeeringSubsets())
}

func TestExportedServicesConfigEntry_DeepCopySubsets(t *testing.T) {
	orig := &ExportedServicesConfigEntry{
		Name: "default",
		Services: []ExportedService{
			{Name: "web", Subsets: subsets("v1")},
		},
	}
	cp := orig.DeepCopy()
	cp.Services[0].Subsets[0].Name = "changed"
	require.Equal(t, "v1", orig.Services[0].Subsets[0].Name)
}
