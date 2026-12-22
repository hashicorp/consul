// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package proxycfg

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/go-hclog"

	"github.com/hashicorp/consul/acl"
	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/consul/discoverychain"
	"github.com/hashicorp/consul/agent/proxycfg/internal/watch"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/agent/xds/config"
	"github.com/hashicorp/consul/lib"
	"github.com/hashicorp/consul/proto/private/pbpeering"
)

// TODO(ingress): Can we think of a better for this bag of data?
// A shared data structure that contains information about discovered upstreams
type ConfigSnapshotUpstreams struct {
	Leaf *structs.IssuedCert

	MeshConfig    *structs.MeshConfigEntry
	MeshConfigSet bool

	// DiscoveryChain is a map of UpstreamID -> CompiledDiscoveryChain's, and
	// is used to determine what services could be targeted by this upstream.
	// We then instantiate watches for those targets.
	DiscoveryChain map[UpstreamID]*structs.CompiledDiscoveryChain

	// WatchedDiscoveryChains is a map of UpstreamID -> CancelFunc's
	// in order to cancel any watches when the proxy's configuration is
	// changed. Ingress gateways and transparent proxies need this because
	// discovery chain watches are added and removed through the lifecycle
	// of a single proxycfg state instance.
	WatchedDiscoveryChains map[UpstreamID]context.CancelFunc

	// WatchedUpstreams is a map of UpstreamID -> (map of TargetID ->
	// CancelFunc's) in order to cancel any watches when the configuration is
	// changed.
	WatchedUpstreams map[UpstreamID]map[string]context.CancelFunc

	// WatchedUpstreamEndpoints is a map of UpstreamID -> (map of
	// TargetID -> CheckServiceNodes) and is used to determine the backing
	// endpoints of an upstream.
	WatchedUpstreamEndpoints map[UpstreamID]map[string]structs.CheckServiceNodes

	// UpstreamPeerTrustBundles is a map of (PeerName -> PeeringTrustBundle).
	// It is used to store trust bundles for upstream TLS transport sockets.
	UpstreamPeerTrustBundles watch.Map[PeerName, *pbpeering.PeeringTrustBundle]

	// WatchedGateways is a map of UpstreamID -> (map of GatewayKey.String() ->
	// CancelFunc) in order to cancel watches for mesh gateways
	WatchedGateways map[UpstreamID]map[string]context.CancelFunc

	// WatchedGatewayEndpoints is a map of UpstreamID -> (map of
	// GatewayKey.String() -> CheckServiceNodes) and is used to determine the
	// backing endpoints of a mesh gateway.
	WatchedGatewayEndpoints map[UpstreamID]map[string]structs.CheckServiceNodes

	// WatchedLocalGWEndpoints is used to store the backing endpoints of
	// a local mesh gateway. Currently, this is used by peered upstreams
	// configured with local mesh gateway mode so that they can watch for
	// gateway endpoints.
	//
	// Note that the string form of GatewayKey is used as the key so empty
	// fields can be normalized in CE.
	//   GatewayKey.String() -> structs.CheckServiceNodes
	WatchedLocalGWEndpoints watch.Map[string, structs.CheckServiceNodes]

	// UpstreamConfig is a map to an upstream's configuration.
	UpstreamConfig map[UpstreamID]*structs.Upstream

	// PassthroughEndpoints is a map of: UpstreamID -> (map of TargetID ->
	// (set of IP addresses)). It contains the upstream endpoints that
	// can be dialed directly by a transparent proxy.
	PassthroughUpstreams map[UpstreamID]map[string]map[string]struct{}

	// PassthroughIndices is a map of: address -> indexedTarget.
	// It is used to track the modify index associated with a passthrough address.
	// Tracking this index helps break ties when a single address is shared by
	// more than one upstream due to a race.
	PassthroughIndices map[string]indexedTarget

	// IntentionUpstreams is a set of upstreams inferred from intentions.
	//
	// This list only applies to proxies registered in 'transparent' mode.
	IntentionUpstreams map[UpstreamID]struct{}

	// PeeredUpstreams is a set of all upstream targets in a local partition.
	//
	// This list only applies to proxies registered in 'transparent' mode.
	PeeredUpstreams map[UpstreamID]struct{}

	// PeerUpstreamEndpoints is a map of UpstreamID -> (set of IP addresses)
	// and used to determine the backing endpoints of an upstream in another
	// peer.
	PeerUpstreamEndpoints watch.Map[UpstreamID, structs.CheckServiceNodes]

	PeerUpstreamEndpointsUseHostnames map[UpstreamID]struct{}

	// PeeredPortUpstreamVIPs maps a peered UpstreamID (including synthetic per-port
	// entries with name "<portName>.<serviceName>") to the virtual IP assigned
	// to it locally. Enterprise multiport peering uses this to emit a distinct
	// outbound filter chain per named port on the dialing proxy.
	PeeredPortUpstreamVIPs map[UpstreamID]string
}

// indexedTarget is used to associate the Raft modify index of a resource
// with the corresponding upstream target.
type indexedTarget struct {
	upstreamID UpstreamID
	targetID   string
	idx        uint64
}

type GatewayKey struct {
	Datacenter string
	Partition  string
}

func (k GatewayKey) String() string {
	resp := k.Datacenter
	if !acl.IsDefaultPartition(k.Partition) {
		resp = k.Partition + "." + resp
	}
	return resp
}

func (k GatewayKey) IsEmpty() bool {
	return k.Partition == "" && k.Datacenter == ""
}

func (k GatewayKey) Matches(dc, partition string) bool {
	return acl.EqualPartitions(k.Partition, partition) && k.Datacenter == dc
}

func gatewayKeyFromString(s string) GatewayKey {
	split := strings.SplitN(s, ".", 2)

	if len(split) == 1 {
		return GatewayKey{Datacenter: split[0], Partition: acl.DefaultPartitionName}
	}
	return GatewayKey{Partition: split[0], Datacenter: split[1]}
}

type configSnapshotConnectProxy struct {
	ConfigSnapshotUpstreams

	InboundPeerTrustBundlesSet bool
	InboundPeerTrustBundles    []*pbpeering.PeeringTrustBundle

	WatchedServiceChecks   map[structs.ServiceID][]structs.CheckType // TODO: missing garbage collection
	PreparedQueryEndpoints map[UpstreamID]structs.CheckServiceNodes  // DEPRECATED:see:WatchedUpstreamEndpoints

	// NOTE: Intentions stores a list of lists as returned by the Intentions
	// Match RPC. So far we only use the first list as the list of matching
	// intentions.
	Intentions    structs.SimplifiedIntentions
	IntentionsSet bool

	DestinationsUpstream watch.Map[UpstreamID, *structs.ServiceConfigEntry]
	DestinationGateways  watch.Map[UpstreamID, structs.CheckServiceNodes]

	// IntentionUpstreamsSet and PeeredUpstreamsSet record that the
	// transparent-proxy upstream lists have been received at least once, even
	// if empty. The xDS bootstrap gate uses them to tell "no upstreams" from
	// "not loaded yet".
	IntentionUpstreamsSet bool
	PeeredUpstreamsSet    bool
}

// isEmpty is a test helper
func (c *configSnapshotConnectProxy) isEmpty() bool {
	if c == nil {
		return true
	}
	return c.Leaf == nil &&
		!c.IntentionsSet &&
		len(c.DiscoveryChain) == 0 &&
		len(c.WatchedDiscoveryChains) == 0 &&
		len(c.WatchedUpstreams) == 0 &&
		len(c.WatchedUpstreamEndpoints) == 0 &&
		c.UpstreamPeerTrustBundles.Len() == 0 &&
		len(c.WatchedGateways) == 0 &&
		len(c.WatchedGatewayEndpoints) == 0 &&
		len(c.WatchedServiceChecks) == 0 &&
		len(c.PreparedQueryEndpoints) == 0 &&
		len(c.UpstreamConfig) == 0 &&
		len(c.PassthroughUpstreams) == 0 &&
		len(c.IntentionUpstreams) == 0 &&
		c.DestinationGateways.Len() == 0 &&
		c.DestinationsUpstream.Len() == 0 &&
		len(c.PeeredUpstreams) == 0 &&
		!c.InboundPeerTrustBundlesSet &&
		!c.IntentionUpstreamsSet &&
		!c.PeeredUpstreamsSet &&
		!c.MeshConfigSet &&
		c.PeerUpstreamEndpoints.Len() == 0 &&
		len(c.PeerUpstreamEndpointsUseHostnames) == 0
}

func (c *configSnapshotConnectProxy) IsImplicitUpstream(uid UpstreamID) bool {
	_, intentionImplicit := c.IntentionUpstreams[uid]
	_, peeringImplicit := c.PeeredUpstreams[uid]
	return intentionImplicit || peeringImplicit
}

func (c *configSnapshotConnectProxy) GetUpstream(uid UpstreamID, entMeta *acl.EnterpriseMeta) (*structs.Upstream, bool) {
	upstream, found := c.UpstreamConfig[uid]
	// We should fallback to the wildcard defaults generated from service-defaults + proxy-defaults
	// whenever we don't find the upstream config.
	if !found {
		wildcardUID := NewWildcardUID(entMeta)
		upstream = c.UpstreamConfig[wildcardUID]
	}

	explicit := upstream != nil && upstream.HasLocalPortOrSocket()
	implicit := c.IsImplicitUpstream(uid)
	return upstream, !implicit && !explicit
}

type configSnapshotTerminatingGateway struct {
	MeshConfig    *structs.MeshConfigEntry
	MeshConfigSet bool

	// WatchedServices is a map of service name to a cancel function. This cancel
	// function is tied to the watch of linked service instances for the given
	// id. If the linked services watch would indicate the removal of
	// a service altogether we then cancel watching that service for its endpoints.
	WatchedServices map[structs.ServiceName]context.CancelFunc

	// WatchedIntentions is a map of service name to a cancel function.
	// This cancel function is tied to the watch of intentions for linked services.
	// As with WatchedServices, intention watches will be cancelled when services
	// are no longer linked to the gateway.
	WatchedIntentions map[structs.ServiceName]context.CancelFunc

	// NOTE: Intentions stores a map of list of lists as returned by the Intentions
	// Match RPC. So far we only use the first list as the list of matching
	// intentions.
	//
	// A key being present implies that we have gotten at least one watch reply for the
	// service. This is logically the same as ConnectProxy.IntentionsSet==true
	Intentions map[structs.ServiceName]structs.SimplifiedIntentions

	// WatchedLeaves is a map of ServiceName to a cancel function.
	// This cancel function is tied to the watch of leaf certs for linked services.
	// As with WatchedServices, leaf watches will be cancelled when services
	// are no longer linked to the gateway.
	WatchedLeaves map[structs.ServiceName]context.CancelFunc

	// ServiceLeaves is a map of ServiceName to a leaf cert.
	// Terminating gateways will present different certificates depending
	// on the service that the caller is trying to reach.
	ServiceLeaves map[structs.ServiceName]*structs.IssuedCert

	// WatchedConfigs is a map of ServiceName to a cancel function. This cancel
	// function is tied to the watch of service configs for linked services. As
	// with WatchedServices, service config watches will be cancelled when
	// services are no longer linked to the gateway.
	WatchedConfigs map[structs.ServiceName]context.CancelFunc

	// ServiceConfigs is a map of service name to the resolved service config
	// for that service.
	ServiceConfigs map[structs.ServiceName]*structs.ServiceConfigResponse

	// WatchedResolvers is a map of ServiceName to a cancel function.
	// This cancel function is tied to the watch of resolvers for linked services.
	// As with WatchedServices, resolver watches will be cancelled when services
	// are no longer linked to the gateway.
	WatchedResolvers map[structs.ServiceName]context.CancelFunc

	// ServiceResolvers is a map of service name to an associated
	// service-resolver config entry for that service.
	ServiceResolvers    map[structs.ServiceName]*structs.ServiceResolverConfigEntry
	ServiceResolversSet map[structs.ServiceName]bool

	// ServiceGroups is a map of service name to the service instances of that
	// service in the local datacenter.
	ServiceGroups map[structs.ServiceName]structs.CheckServiceNodes

	// GatewayServices is a map of service name to the config entry association
	// between the gateway and a service. TLS configuration stored here is
	// used for TLS origination from the gateway to the linked service.
	// This map does not include GatewayServices that represent Endpoints to external
	// destinations.
	GatewayServices map[structs.ServiceName]structs.GatewayService

	// DestinationServices is a map of service name to GatewayServices that represent
	// a destination to an external destination of the service mesh.
	DestinationServices map[structs.ServiceName]structs.GatewayService

	// HostnameServices is a map of service name to service instances with a hostname as the address.
	// If hostnames are configured they must be provided to Envoy via CDS not EDS.
	HostnameServices map[structs.ServiceName]structs.CheckServiceNodes

	// WatchedInboundPeerTrustBundles is a map of service name to a cancel function. This cancel
	// function is tied to the watch of the inbound peer trust bundles for the gateway.
	WatchedInboundPeerTrustBundles map[structs.ServiceName]context.CancelFunc

	// InboundPeerTrustBundles is a map of service name to a list of peering trust bundles.
	// These bundles are used to configure RBAC policies for inbound filter chains on the gateway
	// from services that are in a cluster-peered datacenter.
	InboundPeerTrustBundles map[structs.ServiceName][]*pbpeering.PeeringTrustBundle
}

// ValidServices returns the list of service keys that have enough data to be emitted.
func (c *configSnapshotTerminatingGateway) ValidServices() []structs.ServiceName {
	out := make([]structs.ServiceName, 0, len(c.ServiceGroups))
	for svc := range c.ServiceGroups {
		// It only counts if ALL of our watches have come back (with data or not).

		// Skip the service if we don't know if there is a resolver or not.
		if _, ok := c.ServiceResolversSet[svc]; !ok {
			continue
		}

		// Skip the service if we don't have a cert to present for mTLS.
		if cert, ok := c.ServiceLeaves[svc]; !ok || cert == nil {
			continue
		}

		// Skip the service if we haven't gotten our intentions yet.
		if _, intentionsSet := c.Intentions[svc]; !intentionsSet {
			continue
		}

		// Skip the service if we haven't gotten our service config yet to know
		// the protocol.
		if _, ok := c.ServiceConfigs[svc]; !ok {
			continue
		}

		out = append(out, svc)
	}
	return out
}

// ValidDestinations returns the list of service keys (that represent exclusively endpoints) that have enough data to be emitted.
func (c *configSnapshotTerminatingGateway) ValidDestinations() []structs.ServiceName {
	out := make([]structs.ServiceName, 0, len(c.DestinationServices))
	for svc := range c.DestinationServices {
		// It only counts if ALL of our watches have come back (with data or not).

		// Skip the service if we don't have a cert to present for mTLS.
		if cert, ok := c.ServiceLeaves[svc]; !ok || cert == nil {
			continue
		}

		// Skip the service if we haven't gotten our intentions yet.
		if _, intentionsSet := c.Intentions[svc]; !intentionsSet {
			continue
		}

		// Skip the service if we haven't gotten our service config yet to know
		// the protocol.
		if conf, ok := c.ServiceConfigs[svc]; !ok || len(conf.Destination.Addresses) == 0 {
			continue
		}

		out = append(out, svc)
	}
	return out
}

// isEmpty is a test helper
func (c *configSnapshotTerminatingGateway) isEmpty() bool {
	if c == nil {
		return true
	}
	return len(c.ServiceLeaves) == 0 &&
		len(c.WatchedLeaves) == 0 &&
		len(c.WatchedIntentions) == 0 &&
		len(c.Intentions) == 0 &&
		len(c.ServiceGroups) == 0 &&
		len(c.WatchedServices) == 0 &&
		len(c.ServiceResolvers) == 0 &&
		len(c.ServiceResolversSet) == 0 &&
		len(c.WatchedResolvers) == 0 &&
		len(c.ServiceConfigs) == 0 &&
		len(c.WatchedConfigs) == 0 &&
		len(c.GatewayServices) == 0 &&
		len(c.DestinationServices) == 0 &&
		len(c.HostnameServices) == 0 &&
		!c.MeshConfigSet
}

type PeerServersValue struct {
	Addresses []structs.ServiceAddress
	Index     uint64
	UseCDS    bool
}

type PeeringServiceValue struct {
	Nodes  structs.CheckServiceNodes
	Ports  []string
	UseCDS bool
}

type ServicePortKey struct {
	ServiceName structs.ServiceName
	PortName    string
}

type configSnapshotMeshGateway struct {
	// WatchedServices is a map of service name to a cancel function. This cancel
	// function is tied to the watch of connect enabled services for the given
	// id. If the main datacenter services watch would indicate the removal of
	// a service altogether we then cancel watching that service for its
	// connect endpoints.
	WatchedServices map[structs.ServiceName]context.CancelFunc

	// WatchedServicesSet indicates that the watch on the datacenters services
	// has completed. Even when there are no connect services, this being set
	// (and the Connect roots being available) will be enough for the config
	// snapshot to be considered valid. In the case of Envoy, this allows it to
	// start its listeners even when no services would be proxied and allow its
	// health check to pass.
	WatchedServicesSet bool

	// WatchedGateways is a map of GatewayKeys to a cancel function.
	// This cancel function is tied to the watch of mesh-gateway services in
	// that datacenter/partition.
	WatchedGateways map[string]context.CancelFunc

	// ServiceGroups is a map of service name to the service instances of that
	// service in the local datacenter.
	ServiceGroups map[structs.ServiceName]structs.CheckServiceNodes

	// PeeringServices is a map of peer name -> (map of
	// service name -> CheckServiceNodes) and is used to determine the backing
	// endpoints of a service on a peer.
	PeeringServices map[string]map[structs.ServiceName]PeeringServiceValue

	// WatchedPeeringServices is a map of peer name -> (map of service name ->
	// cancel function) and is used to track watches on services within a peer.
	WatchedPeeringServices map[string]map[structs.ServiceName]context.CancelFunc

	// WatchedPeers is a map of peer name -> cancel functions. It is used to
	// track watches on peers.
	WatchedPeers map[string]context.CancelFunc

	// ServiceResolvers is a map of service name to an associated
	// service-resolver config entry for that service.
	ServiceResolvers map[structs.ServiceName]*structs.ServiceResolverConfigEntry

	// GatewayGroups is a map of datacenter names to services of kind
	// mesh-gateway in that datacenter.
	GatewayGroups map[string]structs.CheckServiceNodes

	// FedStateGateways is a map of datacenter names to mesh gateways in that
	// datacenter.
	FedStateGateways map[string]structs.CheckServiceNodes

	// WatchedLocalServers is a map of (structs.ConsulServiceName -> structs.CheckServiceNodes)`
	// Mesh gateways can spin up watches for local servers both for
	// WAN federation and for peering. This map ensures we only have one
	// watch at a time.
	WatchedLocalServers watch.Map[string, structs.CheckServiceNodes]

	// HostnameDatacenters is a map of datacenters to mesh gateway instances with a hostname as the address.
	// If hostnames are configured they must be provided to Envoy via CDS not EDS.
	HostnameDatacenters map[string]structs.CheckServiceNodes

	// ExportedServicesSlice is a sorted slice of services that are exported to
	// connected peers.
	ExportedServicesSlice []structs.ServiceName

	// ExportedServicesWithPeers is a map of exported service name to a sorted
	// slice of peers that they are exported to.
	ExportedServicesWithPeers map[structs.ServiceName][]string

	// ExportedServicesWithPartitions is a map of exported service name to a
	// sorted slice of partitions that they are exported to within the same
	// datacenter.
	ExportedServicesWithPartitions map[structs.ServiceName][]string

	// ExportedServicesSet indicates that the watch on the list of
	// peer-exported services has completed at least once.
	ExportedServicesSet bool

	// DiscoveryChain is a map of the peer-exported service names to their
	// local compiled discovery chain. This will be populated regardless of
	// L4/L7 status of the chain.
	DiscoveryChain map[structs.ServiceName]*structs.CompiledDiscoveryChain

	// WatchedDiscoveryChains is a map of peer-exported service names to a
	// cancel function.
	WatchedDiscoveryChains map[structs.ServiceName]context.CancelFunc

	// MeshConfig is the mesh config entry that should be used for services
	// fronted by this mesh gateway.
	MeshConfig *structs.MeshConfigEntry

	// MeshConfigSet indicates that the watch on the mesh config entry has
	// completed at least once.
	MeshConfigSet bool

	// Leaf is the leaf cert to be used by this mesh gateway.
	Leaf *structs.IssuedCert

	// LeafCertWatchCancel is a CancelFunc to use when refreshing this gateway's
	// leaf cert watch with different parameters.
	LeafCertWatchCancel context.CancelFunc

	// PeerServers is the map of peering server names to their addresses.
	PeerServers map[string]PeerServersValue

	// PeerServersWatchCancel is a CancelFunc to use when resetting the watch
	// on all peerings as it is enabled/disabled.
	PeerServersWatchCancel context.CancelFunc

	// PeeringTrustBundles is the list of trust bundles for peers where
	// services have been exported to using this mesh gateway.
	PeeringTrustBundles []*pbpeering.PeeringTrustBundle

	// PeeringTrustBundlesSet indicates that the watch on the peer trust
	// bundles has completed at least once.
	PeeringTrustBundlesSet bool

	// ServicePorts tracks which ports each local/exported service exposes.
	// Imported peered services must not be stored here: sender mesh gateways
	// preserve named-port ALPN through the existing SNI passthrough path.
	// Maps ServiceName -> []portName
	// This is populated from service metadata with key "ports" in format "name:number,name:number"
	// Only port names are stored; port numbers are not needed for mesh gateway routing.
	ServicePorts map[structs.ServiceName][]string

	// Limits
	Limits *structs.UpstreamLimits
}

// MeshGatewayValidExportedServices ensures that the following data is present
// if it exists for a service before it returns that in the set of services to
// expose.
//
// - peering info
// - discovery chain
func (c *ConfigSnapshot) MeshGatewayValidExportedServices() []structs.ServiceName {
	out := make([]structs.ServiceName, 0, len(c.MeshGateway.ExportedServicesSlice))
	for _, svc := range c.MeshGateway.ExportedServicesSlice {
		if _, ok := c.MeshGateway.ExportedServicesWithPeers[svc]; !ok && !c.MeshGateway.hasEntExportedService(svc) {
			continue // not possible
		}

		if _, ok := c.MeshGateway.ServiceGroups[svc]; !ok {
			continue // unregistered services
		}

		chain, ok := c.MeshGateway.DiscoveryChain[svc]
		if !ok {
			continue // ignore; not ready
		}

		if structs.IsProtocolHTTPLike(chain.Protocol) {
			if c.MeshGateway.Leaf == nil {
				continue // ignore; not ready
			}
		}
		out = append(out, svc)
	}
	return out
}

func (c *ConfigSnapshot) MeshGatewayHasPartitionExport(svc structs.ServiceName) bool {
	return c.MeshGateway.hasEntPartitionExport(svc)
}

func (c *ConfigSnapshot) GetMeshGatewayEndpoints(key GatewayKey) structs.CheckServiceNodes {
	// Mesh gateways in remote DCs are discovered in two ways:
	//
	//	1. Via an Internal.ServiceDump RPC in the remote DC (GatewayGroups).
	//	2. In the federation state that is replicated from the primary DC (FedStateGateways).
	//
	// We determine which set to use based on whichever contains the highest
	// raft ModifyIndex (and is therefore most up-to-date).
	//
	// Previously, GatewayGroups was always given presedence over FedStateGateways
	// but this was problematic when using mesh gateways for WAN federation.
	//
	// Consider the following example:
	//
	//	- Primary and Secondary DCs are WAN Federated via local mesh gateways.
	//
	//	- Secondary DC's mesh gateway is running on an ephemeral compute instance
	//	  and is abruptly terminated and rescheduled with a *new IP address*.
	//
	//	- Primary DC's mesh gateway is no longer able to connect to the Secondary
	//	  DC as its proxy is configured with the old IP address. Therefore any RPC
	//	  from the Primary to the Secondary DC will fail (including the one to
	//	  discover the gateway's new IP address).
	//
	//	- Secondary DC performs its regular anti-entropy of federation state data
	//	  to the Primary DC (this succeeds as there is still connectivity in this
	//	  direction).
	//
	//	- At this point the Primary DC's mesh gateway should observe the new IP
	//	  address and reconfigure its proxy, however as we always prioritised
	//	  GatewayGroups this didn't happen and the connection remained severed.
	maxModifyIndex := func(vals structs.CheckServiceNodes) uint64 {
		var max uint64
		for _, v := range vals {
			if i := v.Service.ModifyIndex; i > max {
				max = i
			}
		}
		return max
	}

	endpoints := c.MeshGateway.GatewayGroups[key.String()]
	fedStateEndpoints := c.MeshGateway.FedStateGateways[key.String()]

	if maxModifyIndex(fedStateEndpoints) > maxModifyIndex(endpoints) {
		return fedStateEndpoints
	}
	return endpoints
}

func (c *configSnapshotMeshGateway) IsServiceExported(svc structs.ServiceName) bool {
	if c == nil {
		return false
	}

	if _, ok := c.ExportedServicesWithPeers[svc]; ok {
		return true
	}
	return c.hasEntExportedService(svc)
}

func (c *configSnapshotMeshGateway) GatewayKeys() []GatewayKey {
	sz1, sz2 := len(c.GatewayGroups), len(c.FedStateGateways)

	sz := sz1
	if sz2 > sz1 {
		sz = sz2
	}

	keys := make([]GatewayKey, 0, sz)
	for key := range c.FedStateGateways {
		keys = append(keys, gatewayKeyFromString(key))
	}
	for key := range c.GatewayGroups {
		gk := gatewayKeyFromString(key)
		if _, ok := c.FedStateGateways[gk.Datacenter]; !ok {
			keys = append(keys, gk)
		}
	}

	// Always sort the results to ensure we generate deterministic things over
	// xDS, such as mesh-gateway listener filter chains.
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Datacenter != keys[j].Datacenter {
			return keys[i].Datacenter < keys[j].Datacenter
		}
		return keys[i].Partition < keys[j].Partition
	})
	return keys
}

// isEmpty is a test helper
func (c *configSnapshotMeshGateway) isEmpty() bool {
	if c == nil {
		return true
	}
	return len(c.WatchedServices) == 0 &&
		!c.WatchedServicesSet &&
		len(c.WatchedGateways) == 0 &&
		len(c.ServiceGroups) == 0 &&
		len(c.ServiceResolvers) == 0 &&
		len(c.GatewayGroups) == 0 &&
		len(c.FedStateGateways) == 0 &&
		len(c.HostnameDatacenters) == 0 &&
		c.WatchedLocalServers.Len() == 0 &&
		c.isEmptyPeering() &&
		c.entEmptyPeering()
}

// isEmptyPeering is a test helper
func (c *configSnapshotMeshGateway) isEmptyPeering() bool {
	if c == nil {
		return true
	}

	return len(c.ExportedServicesSlice) == 0 &&
		len(c.ExportedServicesWithPeers) == 0 &&
		!c.ExportedServicesSet &&
		len(c.DiscoveryChain) == 0 &&
		len(c.WatchedDiscoveryChains) == 0 &&
		!c.MeshConfigSet &&
		c.LeafCertWatchCancel == nil &&
		c.Leaf == nil &&
		len(c.PeeringTrustBundles) == 0 &&
		!c.PeeringTrustBundlesSet
}

type upstreamIDSet map[UpstreamID]struct{}

func (u upstreamIDSet) add(uid UpstreamID) {
	u[uid] = struct{}{}
}

type routeUpstreamSet map[structs.ResourceReference]upstreamIDSet

func (r routeUpstreamSet) hasUpstream(uid UpstreamID) bool {
	for _, set := range r {
		if _, ok := set[uid]; ok {
			return true
		}
	}
	return false
}

func (r routeUpstreamSet) set(route structs.ResourceReference, set upstreamIDSet) {
	r[route] = set
}

func (r routeUpstreamSet) delete(route structs.ResourceReference) {
	delete(r, route)
}

type (
	listenerUpstreamMap    map[APIGatewayListenerKey]structs.Upstreams
	listenerRouteUpstreams map[structs.ResourceReference]listenerUpstreamMap
)

func (l listenerRouteUpstreams) set(route structs.ResourceReference, listener APIGatewayListenerKey, upstreams structs.Upstreams) {
	if _, ok := l[route]; !ok {
		l[route] = make(listenerUpstreamMap)
	}
	l[route][listener] = upstreams
}

func (l listenerRouteUpstreams) delete(route structs.ResourceReference) {
	delete(l, route)
}

func (l listenerRouteUpstreams) toUpstreams() map[IngressListenerKey]structs.Upstreams {
	listeners := make(map[IngressListenerKey]structs.Upstreams, len(l))
	for _, listenerMap := range l {
		for listener, set := range listenerMap {
			listeners[listener] = append(listeners[listener], set...)
		}
	}
	return listeners
}

type configSnapshotAPIGateway struct {
	ConfigSnapshotUpstreams

	TLSConfig structs.GatewayTLSConfig

	// GatewayConfigLoaded is used to determine if we have received the initial
	// api-gateway config entry yet.
	GatewayConfigLoaded bool
	GatewayConfig       *structs.APIGatewayConfigEntry

	// BoundGatewayConfigLoaded is used to determine if we have received the initial
	// bound-api-gateway config entry yet.
	BoundGatewayConfigLoaded bool
	BoundGatewayConfig       *structs.BoundAPIGatewayConfigEntry

	// LeafCertWatchCancel is a CancelFunc to use when refreshing this gateway's
	// leaf cert watch with different parameters.
	// LeafCertWatchCancel context.CancelFunc

	// Upstreams is a list of upstreams this ingress gateway should serve traffic
	// to. This is constructed from the ingress-gateway config entry, and uses
	// the GatewayServices RPC to retrieve them.
	// TODO Determine if this is updated "for free" or not. If not, we might need
	//   to do some work to populate it in handlerAPIGateway
	Upstreams listenerRouteUpstreams

	// UpstreamsSet is the unique set of UpstreamID the gateway routes to.
	UpstreamsSet routeUpstreamSet

	HTTPRoutes watch.Map[structs.ResourceReference, *structs.HTTPRouteConfigEntry]
	TCPRoutes  watch.Map[structs.ResourceReference, *structs.TCPRouteConfigEntry]

	InlineCertificates     watch.Map[structs.ResourceReference, *structs.InlineCertificateConfigEntry]
	FileSystemCertificates watch.Map[structs.ResourceReference, *structs.FileSystemCertificateConfigEntry]

	// LeafCertWatchCancel is a CancelFunc to use when refreshing this gateway's
	// leaf cert watch with different parameters.
	LeafCertWatchCancel context.CancelFunc

	// LeafCertDNSSANs is the sorted set of DNS Subject Alternative Names most
	// recently requested for the gateway's leaf certificate. It is used to avoid
	// re-establishing the leaf cert watch when the computed SANs have not changed
	// (e.g. on unrelated route updates), preventing needless cert churn.
	LeafCertDNSSANs []string

	// BoundListeners is the reconciled listener state from the bound-api-gateway
	// config entry. Each entry carries both the controller-managed route/cert
	// bindings AND the operator-configured fields (Port, Protocol, TLS, etc.)
	// copied from the corresponding APIGatewayListener at reconcile time.
	BoundListeners map[string]structs.BoundAPIGatewayListener

	// ComposeUpstreamRouting is the final committed feature decision captured
	// for this snapshot. It is always true for agentful gateways.
	ComposeUpstreamRouting bool
}

// activeUpstreamIDs returns the set of UpstreamIDs that will actually be
// rendered into CDS clusters for this gateway. discoveryChainsMissingEndpoints
// uses it to decide which discovery chains may hold the first push.
//
// The traversal mirrors getReadyListeners (agent/xds/listeners_apigateway.go),
// which is what route-backed cluster generation walks. Anything it excludes
// emits no CDS cluster, so gating on it would withhold config for a cluster that
// is never published — at best a stall until the bootstrap-gate timeout. Four
// exclusions matter:
//
//   - Listeners the controller has not finished reconciling: Port 0 or empty
//     Protocol means the APIGatewayListener fields have not been copied onto the
//     BoundAPIGatewayListener yet, so no listener key (and no cluster) is built.
//   - Listeners with a Conflicted status (ListenerIsReady is false).
//   - Routes bound to a listener whose config entry has not been received.
//   - Routes that declare a parent reference to this gateway but were never
//     bound to the listener by the controller. Upstreams is populated from the
//     route's declared parentRefs (referenceIsForListener), and a parentRef with
//     no sectionName matches EVERY listener, so Upstreams is a superset of what
//     actually binds. BoundListeners is the authoritative binding result.
//
// The remaining chains are the ones the gate may legitimately wait on. Chains
// absent from the set entirely are orphans (a backend registered as a watch
// target that never resolved to a served upstream, e.g. a BackendRef whose
// namespace does not exist) or synthesized chains, which carry no EDS targets.
//
// The set is built once per predicate call rather than rescanned per chain. The
// gate evaluates this on every snapshot of every gateway stream until it opens,
// so a per-chain scan would be quadratic in route count on exactly the
// mass-reconnect cold start the gate exists to protect.
//
// TODO(CSL-11921): this covers only route-backed clusters. clustersFromSnapshotAPIGateway
// also emits EDS clusters that getReadyListeners does not walk: makeExtProcUpstreamClusters
// (ext-proc-referenced mesh services) and makeAPIGatewayExtAuthzClusters (ext-authz mesh
// targets, enterprise). A gateway reaching an ext-proc/ext-authz-only mesh target through a
// service-resolver failover could therefore still take a first push with a CDS cluster but no
// matching EDS for that target. Deliberately not addressed here: the ITCO-15826 customer uses
// neither filter, and widening the gated set needs validation in that environment first. To
// close it, union extProcUpstreamIDs (+ the enterprise ext-authz uids) into this set — their
// endpoints already flow through WatchedUpstreamEndpoints[uid], which the predicate reads.
func (c *configSnapshotAPIGateway) activeUpstreamIDs() map[UpstreamID]struct{} {
	active := make(map[UpstreamID]struct{})
	if c.GatewayConfig == nil {
		return active
	}
	for _, boundListener := range c.BoundListeners {
		// A listener the controller has not finished reconciling (no Port or
		// Protocol copied onto the bound listener yet) produces no cluster;
		// getReadyListeners skips it, so gating on it would only stall.
		if boundListener.Port == 0 || boundListener.Protocol == "" {
			continue
		}
		if !c.GatewayConfig.ListenerIsReady(boundListener.Name) {
			continue
		}
		listenerKey := APIGatewayListenerKeyFromBoundListener(boundListener)
		for _, routeRef := range boundListener.Routes {
			switch routeRef.Kind {
			case structs.HTTPRoute:
				if _, ok := c.HTTPRoutes.Get(routeRef); !ok {
					continue
				}
			case structs.TCPRoute:
				if _, ok := c.TCPRoutes.Get(routeRef); !ok {
					continue
				}
			}
			upstreams := c.Upstreams[routeRef][listenerKey]
			for i := range upstreams {
				active[NewUpstreamID(&upstreams[i])] = struct{}{}
			}
		}
	}
	return active
}

func (c *configSnapshotAPIGateway) synthesizeChains(datacenter string, boundListener structs.BoundAPIGatewayListener) ([]structs.IngressService, structs.Upstreams, []*structs.CompiledDiscoveryChain, []error, error) {
	chains := []*structs.CompiledDiscoveryChain{}

	// We leverage the test trust domain knowing
	// that the domain will get overridden if
	// there is a target to something other than an
	// external/peered service. If the below
	// code doesn't get a trust domain due to all the
	// targets being external, the chain will
	// have the domain munged anyway during synthesis.
	trustDomain := connect.TestTrustDomain

DOMAIN_LOOP:
	for _, chain := range c.DiscoveryChain {
		for _, target := range chain.Targets {
			if !target.External {
				domain := connect.TrustDomainForTarget(*target)
				if domain != "" {
					trustDomain = domain
					break DOMAIN_LOOP
				}
			}
		}
	}

	synthesizer := discoverychain.NewGatewayChainSynthesizer(datacenter, trustDomain, boundListener.Name, c.GatewayConfig)
	if c.ComposeUpstreamRouting {
		synthesizer.EnableUpstreamRoutingComposition()
	}
	synthesizer.SetHostname(boundListener.GetHostname())
	var preSkipped []error
	for _, routeRef := range boundListener.Routes {
		switch routeRef.Kind {
		case structs.HTTPRoute:
			route, ok := c.HTTPRoutes.Get(routeRef)
			if !ok || !structs.IsProtocolHTTPLike(string(boundListener.Protocol)) {
				continue
			}
			synthesizer.AddHTTPRoute(*route)
			for _, service := range route.GetServices() {
				id := NewUpstreamIDFromServiceName(structs.NewServiceName(service.Name, &service.EnterpriseMeta))
				if chain := c.DiscoveryChain[id]; chain != nil {
					chains = append(chains, chain)
				}
			}
		case structs.TCPRoute:
			route, ok := c.TCPRoutes.Get(routeRef)
			if !ok || boundListener.Protocol != structs.ListenerProtocolTCP {
				continue
			}
			synthesizer.AddTCPRoute(*route)
			for _, service := range route.GetServices() {
				id := NewUpstreamIDFromServiceName(structs.NewServiceName(service.Name, &service.EnterpriseMeta))
				if chain := c.DiscoveryChain[id]; chain != nil {
					chains = append(chains, chain)
				}
			}
		default:
			// An unrecognized route kind for a single routeRef must not abort
			// synthesis for the rest of this listener (or discard chains already
			// synthesized for other listeners in this same recompile pass). Skip
			// it and record the error for the caller to log as a warning, same as
			// the per-route Compile failures handled in Synthesize().
			preSkipped = append(preSkipped, fmt.Errorf("skipping route %q: unknown route kind %q", routeRef.Name, routeRef.Kind))
			continue
		}
	}

	if len(chains) == 0 {
		return nil, nil, nil, preSkipped, nil
	}

	services, compiled, skipped, err := synthesizer.Synthesize(chains...)
	if err != nil {
		return nil, nil, nil, preSkipped, err
	}
	skipped = append(skipped, preSkipped...)

	// Make the route path's cluster names match the cluster path's. Reported as
	// skipped-route warnings rather than a hard error so one unalignable route
	// does not take down the rest of the listener.
	skipped = append(skipped, alignSynthesizedCustomizationHashes(compiled, c.DiscoveryChain)...)

	// reconstruct the upstreams
	upstreams := make([]structs.Upstream, 0, len(services))
	for _, service := range services {
		upstreams = append(upstreams, structs.Upstream{
			DestinationName:      service.Name,
			DestinationNamespace: service.NamespaceOrDefault(),
			DestinationPartition: service.PartitionOrDefault(),
			IngressHosts:         service.Hosts,
			LocalBindPort:        boundListener.Port,
			Config: map[string]interface{}{
				"protocol": string(boundListener.Protocol),
			},
		})
	}

	return services, upstreams, compiled, skipped, nil
}

// alignSynthesizedCustomizationHashes makes the cluster names produced by the
// ROUTE path agree with the cluster names produced by the CLUSTER path.
//
// Background. Envoy cluster names for a discovery chain run through
// naming.CustomizeClusterName(target.Name, chain), which prefixes "<hash>~" when
// the chain carries a CustomizationHash. A chain gets that hash only when it was
// compiled with an OverrideProtocol that DIFFERS from the service's natural
// protocol (see discoverychain.Compile: `if c.overrideProtocol != c.protocol`).
//
// The two xDS paths reach their chains differently:
//
//   - clusters (xds/clusters.go clustersFromSnapshotAPIGateway) look up
//     DiscoveryChain[<backend service>], which proxycfg compiled with
//     OverrideProtocol set to the LISTENER protocol. When an api-gateway
//     listener declares http2/grpc but the backend's ServiceDefaults says http,
//     those differ, so the emitted cluster is "<hash>~backend...".
//
//   - routes (xds/routes.go routesForAPIGateway) look up the SYNTHESIZED chain
//     for the flattened route, built by GatewayChainSynthesizer.Synthesize.
//     That Compile call passes no OverrideProtocol, so the synthesized chain has
//     an empty CustomizationHash and the route targets plain "backend...".
//
// The route therefore references a cluster that does not exist. Envoy answers
// every request with a 503 and increments
// http.ingress_upstream_<port>.no_cluster. Because api-gateway clusters are
// deduplicated per upstream across listeners, a single mismatched listener takes
// down every listener sharing that backend, including plain http listeners that
// declare no protocol of their own.
//
// The fix copies the hash from the per-service chains the synthesized chain
// actually resolves to, which is by construction the name the cluster path will
// emit. It is applied only when every target agrees on a single non-empty hash:
// CustomizeClusterName stamps one hash across all of a chain's targets, so a
// route fanning out to backends with genuinely different customizations cannot
// be expressed here, and silently stamping one of them would swap a missing
// cluster for a wrong one. Such a route is left alone and reported by the
// caller.
func alignSynthesizedCustomizationHashes(
	compiled []*structs.CompiledDiscoveryChain,
	serviceChains map[UpstreamID]*structs.CompiledDiscoveryChain,
) []error {
	var conflicts []error

	for _, chain := range compiled {
		if chain == nil || chain.CustomizationHash != "" {
			continue
		}

		hashes := make(map[string]struct{})
		for _, target := range chain.Targets {
			if target == nil || target.External {
				continue
			}
			em := acl.NewEnterpriseMetaWithPartition(target.Partition, target.Namespace)
			id := NewUpstreamIDFromServiceName(structs.NewServiceName(target.Service, &em))
			serviceChain := serviceChains[id]
			if serviceChain == nil {
				continue
			}
			// Skip the chain's reference to itself.
			//
			// A synthesized api-gateway chain is named for its listener and is
			// itself published into serviceChains, and its target set includes
			// that same listener name. Reading the hash back through that
			// self-reference asks the chain what it was customized to before
			// this function has decided -- so it contributes the not-yet-set
			// "" and collides with the genuine backend hash, and the
			// disagreement check below then declines to align a chain whose
			// real backends all agree.
			//
			// This is a self-reference, not a backend, and it carries no
			// information about the cluster names the cluster path will emit.
			if serviceChain.ServiceName == chain.ServiceName &&
				serviceChain.Partition == chain.Partition &&
				serviceChain.Namespace == chain.Namespace {
				continue
			}
			hashes[serviceChain.CustomizationHash] = struct{}{}
		}

		// No targets, or every target uncustomized: the unprefixed name the
		// route already uses is correct.
		if len(hashes) == 0 {
			continue
		}
		if len(hashes) > 1 {
			conflicts = append(conflicts, fmt.Errorf(
				"route chain %q resolves to backends with differing protocol customizations; "+
					"cluster names cannot be aligned for all of them", chain.ServiceName))
			continue
		}

		for hash := range hashes {
			if hash != "" {
				chain.CustomizationHash = hash
			}
		}
	}

	return conflicts
}

// discoveryChainsMissingEndpoints returns "uid/targetID" for every synthesized
// discovery-chain target that would be rendered into a CDS cluster but whose EDS
// endpoints are not assembled yet — the targets that make a first xDS push
// CDS/EDS-incoherent and cold-start-crash a gateway's Envoy. The xDS layer
// holds a gateway's FIRST push until this is empty; the list also names the
// blockers in logs. It is always eventually empty for a well-formed config,
// because every target's endpoint watch fires at least once (a zero-instance
// service still yields an empty, valid EDS response).
//
// localKey is the gateway's own locality, used to mirror the gatewayKey logic of
// makeLoadAssignmentEndpointGroup (agent/xds/endpoints.go) for mesh-gateway
// targets; TestDiscoveryChainsMissingEndpoints_MirrorsEndpointGeneration pins the
// two together. Three kinds of target are excluded because they can never be in
// the "CDS present, EDS missing" state: external (DNS clusters, no EDS), peered
// (served via PeerUpstreamEndpoints), and orphan chains not wired to any listener
// upstream (no CDS cluster is emitted, so gating on them would wedge forever).
func (c *configSnapshotAPIGateway) discoveryChainsMissingEndpoints(localKey GatewayKey) []string {
	var missing []string
	activeUpstreams := c.activeUpstreamIDs()
	for uid, chain := range c.DiscoveryChain {
		if chain == nil {
			continue
		}
		// Only gate on chains that will actually be rendered into a CDS cluster.
		// activeUpstreamIDs mirrors getReadyListeners, so a chain missing from
		// the set is one cluster generation skips: an orphan whose backend never
		// resolved to a served upstream (e.g. "gapi-blue/static-client: backend
		// not found"), a route on a conflicted or unbound listener, or a
		// synthesized chain carrying no EDS targets of its own. None of these
		// produce a cluster, so gating on their endpoints would withhold the
		// first push for config that is never published.
		if _, active := activeUpstreams[uid]; !active {
			continue
		}
		targetEndpoints := c.WatchedUpstreamEndpoints[uid]
		gatewayEndpoints := c.WatchedGatewayEndpoints[uid]
		for targetID, target := range chain.Targets {
			if target.External || target.Peer != "" {
				continue
			}
			if _, ok := targetEndpoints[targetID]; !ok {
				// present in CDS but its EDS assignment is not yet available.
				missing = append(missing, uid.String()+"/"+targetID)
				continue
			}
			// Targets that route through a mesh gateway (remote datacenter or
			// remote partition) take their endpoints from the gateway, not the
			// service: makeLoadAssignmentEndpointGroup looks up
			// WatchedGatewayEndpoints[uid][gatewayKey] and returns valid=false
			// if that watch has not fired. CDS has already emitted the cluster
			// by then, so this is the same CDS/EDS incoherence as a missing
			// target endpoint and must gate the first push too.
			//
			// The key selection below mirrors makeLoadAssignmentEndpointGroup
			// (agent/xds/endpoints.go) exactly, including both of its early
			// returns. forMeshGateway is not mirrored because api-gateway
			// clusters are always generated with forMeshGateway=false.
			var gwKey GatewayKey
			switch target.MeshGateway.Mode {
			case structs.MeshGatewayModeRemote:
				gwKey.Datacenter = target.Datacenter
				gwKey.Partition = target.Partition
			case structs.MeshGatewayModeLocal:
				gwKey = localKey
			}

			// An empty key means no mesh gateway is involved (mode none/default,
			// or an unset locality), and a target in our own locality is reached
			// directly. In both cases EDS uses the target endpoints we already
			// confirmed above, so gating on gateway endpoints would block a
			// cluster that Envoy can serve.
			if gwKey.IsEmpty() || localKey.Matches(target.Datacenter, target.Partition) {
				continue
			}

			if _, ok := gatewayEndpoints[gwKey.String()]; !ok {
				missing = append(missing, uid.String()+"/"+targetID+"@"+gwKey.String())
			}
		}
	}
	return missing
}

// valid tests for two valid api gateway snapshot states:
//  1. waiting: the watch on api and bound gateway entries is set, but none were received
//  2. loaded: both the valid config entries AND the leaf certs are set
//
// NOTE: the cold-start completeness gate (ITCO-15826) is intentionally NOT
// enforced here. In this approach it lives in the xDS layer (agent/xds/delta.go),
// which withholds each stream's FIRST push until the snapshot's discovery-chain
// endpoints are assembled. Keeping valid() unchanged means proxycfg keeps
// delivering snapshots normally (no whole-snapshot withholding), so steady-state
// updates under churn are never starved. The completeness predicate
// (discoveryChainsMissingEndpoints) is retained and exposed for the xDS layer.
func (c *configSnapshotAPIGateway) valid() bool {
	waiting := c.GatewayConfigLoaded && len(c.Upstreams) == 0 && c.BoundGatewayConfigLoaded && c.Leaf == nil

	// If we have a leaf, it implies we successfully watched parent resources
	loaded := c.GatewayConfigLoaded && c.BoundGatewayConfigLoaded && c.Leaf != nil

	return waiting || loaded
}

type configSnapshotIngressGateway struct {
	ConfigSnapshotUpstreams

	// TLSConfig is the gateway-level TLS configuration. Listener/service level
	// config is preserved in the Listeners map below.
	TLSConfig structs.GatewayTLSConfig

	// GatewayConfigLoaded is used to determine if we have received the initial
	// ingress-gateway config entry yet.
	GatewayConfigLoaded bool

	// Hosts is the list of extra host entries to add to our leaf cert's DNS SANs.
	Hosts    []string
	HostsSet bool

	// LeafCertWatchCancel is a CancelFunc to use when refreshing this gateway's
	// leaf cert watch with different parameters.
	LeafCertWatchCancel context.CancelFunc

	// Upstreams is a list of upstreams this ingress gateway should serve traffic
	// to. This is constructed from the ingress-gateway config entry, and uses
	// the GatewayServices RPC to retrieve them.
	Upstreams map[IngressListenerKey]structs.Upstreams

	// UpstreamsSet is the unique set of UpstreamID the gateway routes to.
	UpstreamsSet map[UpstreamID]struct{}

	// Listeners is the original listener config from the ingress-gateway config
	// entry to save us trying to pass fields through Upstreams
	Listeners map[IngressListenerKey]structs.IngressListener

	// Defaults is the default configuration for upstream service instances
	Defaults structs.IngressServiceConfig
}

// isEmpty is a test helper
func (c *configSnapshotIngressGateway) isEmpty() bool {
	if c == nil {
		return true
	}
	return len(c.Upstreams) == 0 &&
		len(c.UpstreamsSet) == 0 &&
		len(c.DiscoveryChain) == 0 &&
		len(c.WatchedUpstreams) == 0 &&
		len(c.WatchedUpstreamEndpoints) == 0 &&
		!c.MeshConfigSet
}

// valid tests for two valid ingress snapshot states:
//  1. waiting: the watch on ingress config entries is set, but none were received
//  2. loaded: both the ingress config entry AND the leaf cert are set
func (c *configSnapshotIngressGateway) valid() bool {
	waiting := c.GatewayConfigLoaded && len(c.Upstreams) == 0 && c.Leaf == nil

	// If we have a leaf, it implies we successfully watched parent resources
	loaded := c.GatewayConfigLoaded && c.Leaf != nil

	return waiting || loaded
}

type APIGatewayListenerKey = IngressListenerKey

func APIGatewayListenerKeyFromListener(l structs.APIGatewayListener) APIGatewayListenerKey {
	return APIGatewayListenerKey{Protocol: string(l.Protocol), Port: l.Port}
}

func APIGatewayListenerKeyFromBoundListener(l structs.BoundAPIGatewayListener) APIGatewayListenerKey {
	return APIGatewayListenerKey{Protocol: string(l.Protocol), Port: l.Port}
}

type IngressListenerKey struct {
	Protocol string
	Port     int
}

func (k *IngressListenerKey) RouteName() string {
	return fmt.Sprintf("%d", k.Port)
}

func IngressListenerKeyFromGWService(s structs.GatewayService) IngressListenerKey {
	return IngressListenerKey{Protocol: s.Protocol, Port: s.Port}
}

func IngressListenerKeyFromListener(l structs.IngressListener) IngressListenerKey {
	return IngressListenerKey{Protocol: l.Protocol, Port: l.Port}
}

// ConfigSnapshot captures all the resulting config needed for a proxy instance.
// It is meant to be point-in-time coherent and is used to deliver the current
// config state to observers who need it to be pushed in (e.g. XDS server).
type ConfigSnapshot struct {
	Kind                  structs.ServiceKind
	Service               string
	ServiceLocality       *structs.Locality
	ProxyID               ProxyID
	Address               string
	Port                  int
	Ports                 structs.ServicePorts
	ServiceMeta           map[string]string
	TaggedAddresses       map[string]structs.ServiceAddress
	Proxy                 structs.ConnectProxyConfig
	Datacenter            string
	IntentionDefaultAllow bool
	Locality              GatewayKey
	JWTProviders          map[string]*structs.JWTProviderConfigEntry

	// LocalizedDNSEnabled reports whether the featuregate.LocalizedDNS feature
	// is enabled. When false, xDS generation must not add the inline virtual
	// DNS listener or the egress recursor DNS listener to connect-proxy
	// sidecars, regardless of virtual IP or recursor configuration.
	LocalizedDNSEnabled bool

	ServerSNIFn ServerSNIFunc
	Roots       *structs.IndexedCARoots

	// connect-proxy specific
	ConnectProxy configSnapshotConnectProxy

	// terminating-gateway specific
	TerminatingGateway configSnapshotTerminatingGateway

	// mesh-gateway specific
	MeshGateway configSnapshotMeshGateway

	// ingress-gateway specific
	IngressGateway configSnapshotIngressGateway

	// api-gateway specific
	APIGateway configSnapshotAPIGateway

	// computedFields exists as a place to store relatively expensive
	// computed data (such as parsed opaque maps) rather than parsing it
	// multiple times during xDS generation. All data in this should be
	// lazy-loaded / memoized when requested.
	computedFields computedFields
}

type computedFields struct {
	xdsCommonConfig *config.XDSCommonConfig
	proxyConfig     *config.ProxyConfig
	gatewayConfig   *config.GatewayConfig
}

// APIGatewayDiscoveryChainsMissingEndpoints exposes discoveryChainsMissingEndpoints
// to the xDS bootstrap gate; it returns nil for non-api-gateway kinds. See
// discoveryChainsMissingEndpoints for what "missing" means.
func (s *ConfigSnapshot) APIGatewayDiscoveryChainsMissingEndpoints() []string {
	if s.Kind != structs.ServiceKindAPIGateway {
		return nil
	}
	return s.APIGateway.discoveryChainsMissingEndpoints(s.Locality)
}

// Valid returns whether or not the snapshot has all required fields filled yet.
func (s *ConfigSnapshot) Valid() bool {
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		if s.Proxy.Mode == structs.ProxyModeTransparent && !s.ConnectProxy.MeshConfigSet {
			return false
		}
		return s.Roots != nil &&
			s.ConnectProxy.Leaf != nil &&
			s.ConnectProxy.IntentionsSet &&
			s.ConnectProxy.MeshConfigSet

	case structs.ServiceKindTerminatingGateway:
		return s.Roots != nil &&
			s.TerminatingGateway.MeshConfigSet

	case structs.ServiceKindMeshGateway:
		if s.MeshGateway.WatchedLocalServers.Len() == 0 {
			if s.ServiceMeta[structs.MetaWANFederationKey] == "1" {
				return false
			}
			if cfg := s.MeshConfig(); cfg.PeerThroughMeshGateways() {
				return false
			}
		}
		return s.Roots != nil &&
			(s.MeshGateway.WatchedServicesSet || len(s.MeshGateway.ServiceGroups) > 0) &&
			s.MeshGateway.ExportedServicesSet &&
			s.MeshGateway.MeshConfigSet &&
			s.MeshGateway.PeeringTrustBundlesSet

	case structs.ServiceKindIngressGateway:
		return s.Roots != nil &&
			s.IngressGateway.valid() &&
			s.IngressGateway.HostsSet &&
			s.IngressGateway.MeshConfigSet

	case structs.ServiceKindAPIGateway:
		// TODO Is this the proper set of things to validate?
		return s.Roots != nil &&
			s.APIGateway.valid() &&
			s.APIGateway.MeshConfigSet
	default:
		return false
	}
}

// Clone makes a deep copy of the snapshot we can send to other goroutines
// without worrying that they will racily read or mutate shared maps etc.
func (s *ConfigSnapshot) Clone() *ConfigSnapshot {
	snap := s.DeepCopy()
	snap.computedFields = computedFields{}

	// nil these out as anything receiving one of these clones does not need them and should never "cancel" our watches
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		// common with connect-proxy and ingress-gateway
		snap.ConnectProxy.WatchedUpstreams = nil
		snap.ConnectProxy.WatchedGateways = nil
		snap.ConnectProxy.WatchedDiscoveryChains = nil
	case structs.ServiceKindTerminatingGateway:
		snap.TerminatingGateway.WatchedServices = nil
		snap.TerminatingGateway.WatchedIntentions = nil
		snap.TerminatingGateway.WatchedLeaves = nil
		snap.TerminatingGateway.WatchedConfigs = nil
		snap.TerminatingGateway.WatchedResolvers = nil
	case structs.ServiceKindMeshGateway:
		snap.MeshGateway.WatchedGateways = nil
		snap.MeshGateway.WatchedServices = nil
	case structs.ServiceKindIngressGateway:
		// common with connect-proxy and ingress-gateway
		snap.IngressGateway.WatchedUpstreams = nil
		snap.IngressGateway.WatchedGateways = nil
		snap.IngressGateway.WatchedDiscoveryChains = nil
		// only ingress-gateway
		snap.IngressGateway.LeafCertWatchCancel = nil
	case structs.ServiceKindAPIGateway:
		// common with connect-proxy and api-gateway
		snap.APIGateway.WatchedUpstreams = nil
		snap.APIGateway.WatchedGateways = nil
		snap.APIGateway.WatchedDiscoveryChains = nil

		// only api-gateway
		// snap.APIGateway.LeafCertWatchCancel = nil
		// snap.APIGateway.
	}

	return snap
}

func (s *ConfigSnapshot) Leaf() *structs.IssuedCert {
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		return s.ConnectProxy.Leaf
	case structs.ServiceKindIngressGateway:
		return s.IngressGateway.Leaf
	case structs.ServiceKindAPIGateway:
		return s.APIGateway.Leaf
	case structs.ServiceKindMeshGateway:
		return s.MeshGateway.Leaf
	default:
		return nil
	}
}

func (s *ConfigSnapshot) PeeringTrustBundles() []*pbpeering.PeeringTrustBundle {
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		return s.ConnectProxy.InboundPeerTrustBundles
	case structs.ServiceKindMeshGateway:
		return s.MeshGateway.PeeringTrustBundles
	default:
		return nil
	}
}

// RootPEMs returns all PEM-encoded public certificates for the root CA.
func (s *ConfigSnapshot) RootPEMs() string {
	var rootPEMs string
	for _, root := range s.Roots.Roots {
		rootPEMs += lib.EnsureTrailingNewline(root.RootCert)
	}
	return rootPEMs
}

func (s *ConfigSnapshot) MeshConfig() *structs.MeshConfigEntry {
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		return s.ConnectProxy.MeshConfig
	case structs.ServiceKindIngressGateway:
		return s.IngressGateway.MeshConfig
	case structs.ServiceKindAPIGateway:
		return s.APIGateway.MeshConfig
	case structs.ServiceKindTerminatingGateway:
		return s.TerminatingGateway.MeshConfig
	case structs.ServiceKindMeshGateway:
		return s.MeshGateway.MeshConfig
	default:
		return nil
	}
}

// IsMultiport returns whether the service is configured with multiple ports.
// This is true when Ports is specified and non-empty, otherwise false.
func (s *ConfigSnapshot) IsMultiport() bool {
	return len(s.Ports) > 0
}

func (s *ConfigSnapshot) MeshConfigTLSIncoming() *structs.MeshDirectionalTLSConfig {
	mesh := s.MeshConfig()
	if mesh == nil || mesh.TLS == nil {
		return nil
	}
	return mesh.TLS.Incoming
}

func (s *ConfigSnapshot) MeshConfigTLSOutgoing() *structs.MeshDirectionalTLSConfig {
	mesh := s.MeshConfig()
	if mesh == nil || mesh.TLS == nil {
		return nil
	}
	return mesh.TLS.Outgoing
}

func (s *ConfigSnapshot) ToConfigSnapshotUpstreams() (*ConfigSnapshotUpstreams, error) {
	switch s.Kind {
	case structs.ServiceKindConnectProxy:
		return &s.ConnectProxy.ConfigSnapshotUpstreams, nil
	case structs.ServiceKindIngressGateway:
		return &s.IngressGateway.ConfigSnapshotUpstreams, nil
	case structs.ServiceKindAPIGateway:
		return &s.APIGateway.ConfigSnapshotUpstreams, nil
	default:
		// This is a coherence check and should never fail
		return nil, fmt.Errorf("No upstream snapshot for gateway mode %q", s.Kind)
	}
}

// PeeredUpstreamPortVIPs returns the per-port virtual IPs assigned locally for a
// base peered upstream, keyed by named port. Enterprise multiport peering stores
// these under synthetic upstream IDs whose Name is "<portName>.<baseServiceName>"
// and which share the base upstream's Peer and partition/namespace. The base
// upstream itself (Name == baseServiceName) is excluded. Returns nil if none.
func (u *ConfigSnapshotUpstreams) PeeredUpstreamPortVIPs(base UpstreamID) map[string]string {
	// An explicit destination_port upstream is already scoped to one named
	// port and must not be expanded into the service's complete port set.
	if base.DestinationPort != "" || len(u.PeeredPortUpstreamVIPs) == 0 {
		return nil
	}

	suffix := "." + base.Name
	var out map[string]string
	for uid, vip := range u.PeeredPortUpstreamVIPs {
		if vip == "" || uid.Peer != base.Peer || uid.Name == base.Name {
			continue
		}
		if !acl.EqualPartitions(uid.PartitionOrDefault(), base.PartitionOrDefault()) ||
			uid.NamespaceOrDefault() != base.NamespaceOrDefault() {
			continue
		}
		if !strings.HasSuffix(uid.Name, suffix) {
			continue
		}

		portName := strings.TrimSuffix(uid.Name, suffix)
		if portName == "" || strings.Contains(portName, ".") {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[portName] = vip
	}
	return out
}

func (u *ConfigSnapshotUpstreams) UpstreamPeerMeta(uid UpstreamID) (structs.PeeringServiceMeta, bool) {
	nodes, _ := u.PeerUpstreamEndpoints.Get(uid)
	if len(nodes) == 0 {
		return structs.PeeringServiceMeta{}, false
	}

	// In agent/rpc/peering/subscription_manager.go we denormalize the
	// PeeringServiceMeta data onto each replicated service instance to convey
	// this information back to the importing side of the peering.
	//
	// This data is guaranteed (subject to any eventual consistency lag around
	// updates) to be the same across all instances, so we only need to take
	// the first item.
	//
	// TODO(peering): consider replicating this "common to all instances" data
	// using a different replication type and persist it separately in the
	// catalog to avoid this weird construction.
	csn := nodes[0]
	if csn.Service == nil {
		return structs.PeeringServiceMeta{}, false
	}
	return *csn.Service.Connect.PeerMeta, true
}

// PeeredUpstreamIDs returns a slice of peered UpstreamIDs from explicit config entries
// and implicit imported services.
// Upstreams whose trust bundles have not been stored in the snapshot are ignored.
func (u *ConfigSnapshotUpstreams) PeeredUpstreamIDs() []UpstreamID {
	out := make([]UpstreamID, 0, u.PeerUpstreamEndpoints.Len())
	u.PeerUpstreamEndpoints.ForEachKey(func(uid UpstreamID) bool {
		if _, ok := u.PeerUpstreamEndpoints.Get(uid); !ok {
			// uid might exist in the map but if Set hasn't been called, skip for now.
			return true
		}

		if _, ok := u.UpstreamPeerTrustBundles.Get(uid.Peer); !ok {
			// The trust bundle for this upstream is not available yet, skip for now.
			return true
		}
		out = append(out, uid)
		return true
	})
	return out
}

// GetXDSCommonConfig attempts to parse and return the xds config from the config snapshot.
// Subsequent calls to this function will return the temporary cached value to reduce
// cost of parsing. This function always returns a non-nil pointer to a config.
// Any errors will be output to the logger during the initial parse time only.
func (s *ConfigSnapshot) GetXDSCommonConfig(logger hclog.Logger) *config.XDSCommonConfig {
	if s.computedFields.xdsCommonConfig == nil {
		cfg, err := config.ParseXDSCommonConfig(s.Proxy.Config)
		s.computedFields.xdsCommonConfig = &cfg
		if err != nil {
			// Don't hard fail on a config typo, just warn. The parse func returns
			// default config if there is an error so it's safe to continue.
			logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
		}
	}
	return s.computedFields.xdsCommonConfig
}

// GetProxyConfig attempts to parse and return the proxy config from the config snapshot.
// Subsequent calls to this function will return the temporary cached value to reduce
// cost of parsing. This function always returns a non-nil pointer to a config.
// Any errors will be output to the logger during the initial parse time only.
func (s *ConfigSnapshot) GetProxyConfig(logger hclog.Logger) *config.ProxyConfig {
	if s.computedFields.proxyConfig == nil {
		cfg, err := config.ParseProxyConfig(s.Proxy.Config)
		s.computedFields.proxyConfig = &cfg
		if err != nil {
			// Don't hard fail on a config typo, just warn. The parse func returns
			// default config if there is an error so it's safe to continue.
			logger.Warn("failed to parse proxy Connect.Proxy.Config", "error", err)
		}
	}
	return s.computedFields.proxyConfig
}

// GetGatewayConfig attempts to parse and return the gateway config from the config snapshot.
// Subsequent calls to this function will return the temporary cached value to reduce
// cost of parsing. This function always returns a non-nil pointer to a config.
// Any errors will be output to the logger during the initial parse time only.
func (s *ConfigSnapshot) GetGatewayConfig(logger hclog.Logger) *config.GatewayConfig {
	if s.computedFields.gatewayConfig == nil {
		cfg, err := config.ParseGatewayConfig(s.Proxy.Config)
		s.computedFields.gatewayConfig = &cfg
		if err != nil {
			// Don't hard fail on a config typo, just warn. The parse func returns
			// default config if there is an error so it's safe to continue.
			logger.Warn("failed to parse gateway Connect.Proxy.Config", "error", err)
		}
	}
	return s.computedFields.gatewayConfig
}
