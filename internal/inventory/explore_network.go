package inventory

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ityashag/infraglass/internal/policy"
)

// Network is the AWS network structure found in a snapshot: VPCs with their subnets, routes and
// gateways, what is placed where, and security groups with their rules and users. It is built
// from attribute values only.
type Network struct {
	VPCs           []*VPC           `json:"vpcs"`
	SecurityGroups []*SecurityGroup `json:"security_groups"`
}

// VPC is one VPC and everything found inside it.
type VPC struct {
	Address     string        `json:"address"`
	ID          string        `json:"id,omitempty"`
	Name        string        `json:"name,omitempty"`
	CIDR        string        `json:"cidr,omitempty"`
	Subnets     []*Subnet     `json:"subnets"`
	RouteTables []*RouteTable `json:"route_tables"`
	Gateways    []*Gateway    `json:"gateways"`
	// SecurityGroups lists the addresses of security groups in this VPC.
	SecurityGroups []string `json:"security_groups"`
}

// Subnet is one subnet, whether it routes to the internet, and what runs in it.
type Subnet struct {
	Address    string   `json:"address"`
	ID         string   `json:"id,omitempty"`
	Name       string   `json:"name,omitempty"`
	CIDR       string   `json:"cidr,omitempty"`
	Zone       string   `json:"zone,omitempty"`
	Public     bool     `json:"public"`
	Reason     string   `json:"reason"`
	RouteTable string   `json:"route_table,omitempty"`
	Resources  []string `json:"resources"`
}

// RouteTable is a route table and where it sends traffic.
type RouteTable struct {
	Address string   `json:"address"`
	ID      string   `json:"id,omitempty"`
	Main    bool     `json:"main,omitempty"`
	Routes  []Route  `json:"routes"`
	Subnets []string `json:"subnets"`
}

// Route is one destination and its target.
type Route struct {
	Destination   string `json:"destination"`
	Target        string `json:"target"`
	TargetKind    string `json:"target_kind"`
	TargetAddress string `json:"target_address,omitempty"`
}

// Gateway is an internet, NAT, egress-only or transit gateway, or a VPC endpoint.
type Gateway struct {
	Address string `json:"address"`
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
}

// SecurityGroup is a security group's rules and the resources that use it.
type SecurityGroup struct {
	Address  string           `json:"address"`
	ID       string           `json:"id,omitempty"`
	Name     string           `json:"name,omitempty"`
	VPC      string           `json:"vpc,omitempty"`
	Ingress  []SGRule         `json:"ingress"`
	Egress   []SGRule         `json:"egress"`
	UsedBy   []string         `json:"used_by"`
	Findings []policy.Finding `json:"findings,omitempty"`
}

// SGRule is one rule. Sources are CIDRs, prefix lists or security group addresses.
type SGRule struct {
	Protocol    string   `json:"protocol"`
	Ports       string   `json:"ports"`
	Sources     []string `json:"sources"`
	Description string   `json:"description,omitempty"`
	From        string   `json:"from_address,omitempty"`
}

// sensitivePorts are ports where internet exposure is high risk.
var sensitivePorts = map[int]string{
	22: "SSH", 3389: "RDP", 3306: "MySQL", 5432: "PostgreSQL", 1433: "SQL Server", 1521: "Oracle",
	27017: "MongoDB", 6379: "Redis", 11211: "Memcached", 9200: "Elasticsearch", 5439: "Redshift",
	2375: "Docker", 2379: "etcd", 5601: "Kibana", 9092: "Kafka",
}

// netBuilder holds the lookups while the network is assembled.
type netBuilder struct {
	n          *Network
	idx        idIndex
	vpcByID    map[string]*VPC
	subnetByID map[string]*Subnet
	rtByID     map[string]*RouteTable
	sgByID     map[string]*SecurityGroup
	subnets    []*Subnet
	subnetVPC  map[*Subnet]string
	types      map[string]string // address to resource type
	modules    map[string]string // address to module path
	names      map[string]string // address to resource name
}

// keys identifies what attr points at: its value (or values), or, when the value is still
// unknown in a plan, "addr:" keys for the instances its configuration refers to. Containers
// are registered under both, and never under an empty key.
func (nb *netBuilder) keys(r *Resource, attr string) []string {
	v := valuesOf(r)
	if s := str(v, attr); s != "" {
		return []string{s}
	}
	if l := strs(v, attr); len(l) > 0 {
		return l
	}
	if !unknown(v, attr) {
		return nil // known to be empty or null: nothing to follow
	}
	var out []string
	for _, a := range r.refs[attr] {
		out = append(out, "addr:"+a)
	}
	if len(out) == 0 && attr == "vpc_id" {
		// Modules often pass the VPC ID through a local, which the plan's configuration doesn't
		// include. A module that creates exactly one VPC can only mean that one.
		if vpc := nb.onlyVPC(r.Module); vpc != "" {
			out = append(out, "addr:"+vpc)
		}
	}
	return out
}

// onlyVPC is the address of the one VPC created in module, if there is exactly one.
func (nb *netBuilder) onlyVPC(module string) string {
	found := ""
	for addr, typ := range nb.types {
		if (typ == "aws_vpc" || typ == "aws_default_vpc") && nb.modules[addr] == module {
			if found != "" {
				return ""
			}
			found = addr
		}
	}
	return found
}

// key is keys when it names exactly one target, else "". When the configuration names several
// (coalescelist(aws_route_table.database[*].id, aws_route_table.private[*].id), say), the one with
// the referring resource's own name wins, as modules name them: the database association goes
// with the database route table when there is one.
func (nb *netBuilder) key(r *Resource, attr string) string {
	k := nb.keys(r, attr)
	if len(k) == 1 {
		return k[0]
	}
	var same []string
	for _, c := range k {
		if a, ok := strings.CutPrefix(c, "addr:"); ok && nb.names[a] == r.Name {
			same = append(same, c)
		}
	}
	if len(same) == 1 {
		return same[0]
	}
	return ""
}

// register adds an entry under a resource's ID (when known) and its address.
func register[T any](m map[string]T, id, addr string, v T) {
	if id != "" {
		m[id] = v
	}
	m["addr:"+addr] = v
}

// targetKinds names the route target a resource type is, for routes whose target ID is unknown.
var targetKinds = map[string]string{
	"aws_internet_gateway": "internet", "aws_egress_only_internet_gateway": "egress-only", "aws_nat_gateway": "nat",
	"aws_ec2_transit_gateway": "transit", "aws_vpc_peering_connection": "peering", "aws_vpc_endpoint": "endpoint",
	"aws_network_interface": "interface", "aws_vpn_gateway": "vpn",
}

// fillTarget completes a route whose target ID is unknown from the references of attrs.
func (nb *netBuilder) fillTarget(route *Route, r *Resource, attrs ...string) {
	if route.Target != "" {
		return
	}
	var found []string
	for _, attr := range attrs {
		for _, a := range r.refs[attr] {
			if targetKinds[nb.types[a]] != "" {
				found = appendUnique(found, a)
			}
		}
	}
	if len(found) == 1 {
		route.Target, route.TargetAddress, route.TargetKind = found[0], found[0], targetKinds[nb.types[found[0]]]
	}
}

func buildNetwork(rs []*Resource) *Network {
	nb := &netBuilder{
		n: &Network{VPCs: []*VPC{}, SecurityGroups: []*SecurityGroup{}}, idx: newIDIndex(rs),
		vpcByID: map[string]*VPC{}, subnetByID: map[string]*Subnet{}, rtByID: map[string]*RouteTable{},
		sgByID: map[string]*SecurityGroup{}, subnetVPC: map[*Subnet]string{}, types: map[string]string{}, modules: map[string]string{}, names: map[string]string{},
	}
	for _, r := range rs {
		nb.types[r.Address] = r.Type
		nb.modules[r.Address] = r.Module
		nb.names[r.Address] = r.Name
	}
	for _, r := range rs {
		if r.Type == "aws_vpc" || r.Type == "aws_default_vpc" {
			v := valuesOf(r)
			vpc := &VPC{
				Address: r.Address, ID: str(v, "id"), Name: tagName(v), CIDR: str(v, "cidr_block"),
				Subnets: []*Subnet{}, RouteTables: []*RouteTable{}, Gateways: []*Gateway{}, SecurityGroups: []string{},
			}
			nb.n.VPCs = append(nb.n.VPCs, vpc)
			register(nb.vpcByID, vpc.ID, r.Address, vpc)
		}
	}
	for _, r := range rs {
		nb.addContainer(r)
	}
	for _, r := range rs {
		nb.addReference(r)
		nb.place(r)
	}
	nb.placeBySubnetGroup(rs)
	nb.finish()
	if len(nb.n.VPCs) == 0 && len(nb.n.SecurityGroups) == 0 {
		return nil
	}
	return nb.n
}

// addContainer reads subnets, route tables and security groups.
func (nb *netBuilder) addContainer(r *Resource) {
	v := valuesOf(r)
	switch r.Type {
	case "aws_subnet":
		sn := &Subnet{Address: r.Address, ID: str(v, "id"), Name: tagName(v), CIDR: str(v, "cidr_block"), Zone: str(v, "availability_zone"), Resources: []string{}}
		nb.subnets = append(nb.subnets, sn)
		register(nb.subnetByID, sn.ID, r.Address, sn)
		nb.subnetVPC[sn] = nb.key(r, "vpc_id")
	case "aws_route_table", "aws_default_route_table":
		// The default route table is the VPC's main route table.
		rt := &RouteTable{Address: r.Address, ID: str(v, "id"), Main: r.Type == "aws_default_route_table", Routes: []Route{}, Subnets: []string{}}
		routes := blocks(v, "route")
		for _, b := range routes {
			route := routeFrom(b, nb.idx)
			if len(routes) == 1 {
				// Inline routes share one expression, so a lone route's target is unambiguous.
				nb.fillTarget(&route, r, "route")
			}
			rt.Routes = append(rt.Routes, route)
		}
		register(nb.rtByID, rt.ID, r.Address, rt)
		if vpc := nb.vpcByID[nb.key(r, "vpc_id")]; vpc != nil {
			vpc.RouteTables = append(vpc.RouteTables, rt)
		}
	case "aws_security_group", "aws_default_security_group":
		sg := &SecurityGroup{Address: r.Address, ID: str(v, "id"), Name: str(v, "name"), VPC: nb.key(r, "vpc_id"), Ingress: []SGRule{}, Egress: []SGRule{}, UsedBy: []string{}}
		for _, b := range blocks(v, "ingress") {
			sg.Ingress = append(sg.Ingress, sgRuleFrom(b, nb.idx))
		}
		for _, b := range blocks(v, "egress") {
			sg.Egress = append(sg.Egress, sgRuleFrom(b, nb.idx))
		}
		nb.n.SecurityGroups = append(nb.n.SecurityGroups, sg)
		register(nb.sgByID, sg.ID, r.Address, sg)
	}
}

// addReference reads routes, associations, gateways, endpoints and standalone rules.
func (nb *netBuilder) addReference(r *Resource) {
	v := valuesOf(r)
	switch r.Type {
	case "aws_route":
		if rt := nb.rtByID[nb.key(r, "route_table_id")]; rt != nil {
			route := routeFrom(v, nb.idx)
			nb.fillTarget(&route, r, "gateway_id", "nat_gateway_id", "egress_only_gateway_id", "transit_gateway_id",
				"vpc_peering_connection_id", "vpc_endpoint_id", "network_interface_id")
			rt.Routes = append(rt.Routes, route)
		}
	case "aws_route_table_association":
		rt, sn := nb.rtByID[nb.key(r, "route_table_id")], nb.subnetByID[nb.key(r, "subnet_id")]
		if rt != nil && sn != nil {
			sn.RouteTable = rt.Address
			rt.Subnets = append(rt.Subnets, sn.Address)
		}
	case "aws_main_route_table_association":
		if rt := nb.rtByID[nb.key(r, "route_table_id")]; rt != nil {
			rt.Main = true
		}
	case "aws_internet_gateway", "aws_egress_only_internet_gateway":
		kind := map[string]string{"aws_internet_gateway": "internet", "aws_egress_only_internet_gateway": "egress-only"}[r.Type]
		if vpc := nb.vpcByID[nb.key(r, "vpc_id")]; vpc != nil {
			vpc.Gateways = append(vpc.Gateways, &Gateway{Address: r.Address, Kind: kind, ID: str(v, "id")})
		}
	case "aws_nat_gateway":
		if sn := nb.subnetByID[nb.key(r, "subnet_id")]; sn != nil {
			if vpc := nb.vpcByID[nb.subnetVPC[sn]]; vpc != nil {
				vpc.Gateways = append(vpc.Gateways, &Gateway{Address: r.Address, Kind: "nat", ID: str(v, "id"), Subnet: sn.Address})
			}
		}
	case "aws_vpc_endpoint":
		if vpc := nb.vpcByID[nb.key(r, "vpc_id")]; vpc != nil {
			vpc.Gateways = append(vpc.Gateways, &Gateway{Address: r.Address, Kind: "endpoint " + endpointService(str(v, "service_name")), ID: str(v, "id")})
		}
	case "aws_security_group_rule", "aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule":
		sg := nb.sgByID[nb.key(r, "security_group_id")]
		if sg == nil {
			return
		}
		rule := sgRuleFrom(v, nb.idx)
		rule.From = r.Address
		for _, attr := range []string{"referenced_security_group_id", "source_security_group_id"} {
			if unknown(v, attr) {
				rule.Sources = append(rule.Sources, refsOfType(r, attr, "aws_security_group", nb.types)...)
			}
		}
		if len(rule.Sources) == 0 {
			// The source isn't known yet: name what it comes from, or say it's unknown.
			for _, attr := range []string{"cidr_ipv4", "cidr_ipv6", "prefix_list_id", "cidr_blocks", "ipv6_cidr_blocks", "prefix_list_ids"} {
				if _, present := v[attr]; present && unknown(v, attr) {
					if refs := r.refs[attr]; len(refs) > 0 {
						rule.Sources = append(rule.Sources, refs...)
					} else {
						rule.Sources = append(rule.Sources, UnknownPlaceholder)
					}
				}
			}
		}
		if str(v, "type") == "egress" || r.Type == "aws_vpc_security_group_egress_rule" {
			sg.Egress = append(sg.Egress, rule)
		} else {
			sg.Ingress = append(sg.Ingress, rule)
		}
	}
}

// place records which subnets a resource sits in and which security groups it uses, by
// attribute name, for every resource type.
func (nb *netBuilder) place(r *Resource) {
	v := valuesOf(r)
	if !notPlaced[r.Type] {
		for _, id := range append(idsUnder(v, "subnet"), nb.refKeys(r, "subnet", "aws_subnet")...) {
			if sn := nb.subnetByID[id]; sn != nil {
				sn.Resources = appendUnique(sn.Resources, r.Address)
			}
		}
	}
	// Rules belong to a group rather than using it, and a VPC's default_security_group_id names
	// the group the VPC comes with.
	if strings.HasPrefix(r.Type, "aws_security_group") || strings.HasPrefix(r.Type, "aws_vpc_security_group") ||
		r.Type == "aws_vpc" || r.Type == "aws_default_vpc" || r.Type == "aws_default_security_group" {
		return
	}
	for _, id := range append(idsUnder(v, "security_group"), nb.refKeys(r, "security_group", "aws_security_group")...) {
		if sg := nb.sgByID[id]; sg != nil {
			sg.UsedBy = appendUnique(sg.UsedBy, r.Address)
		}
	}
}

// notPlaced are types that name subnets without sitting in them: the subnet itself, what links
// a subnet to a route table, NAT gateways (shown as gateways) and subnet groups (what uses the
// group is placed instead).
var notPlaced = map[string]bool{
	"aws_subnet": true, "aws_route_table_association": true, "aws_nat_gateway": true,
	"aws_db_subnet_group": true, "aws_elasticache_subnet_group": true, "aws_redshift_subnet_group": true,
	"aws_dms_replication_subnet_group": true, "aws_docdb_subnet_group": true, "aws_neptune_subnet_group": true,
	"aws_network_acl": true, "aws_default_network_acl": true, "aws_network_acl_association": true,
}

// refKeys returns "addr:" keys for the instances of typ that r's attributes named like key
// refer to, for values that are unknown in a plan.
func (nb *netBuilder) refKeys(r *Resource, key, typ string) []string {
	var out []string
	v := valuesOf(r)
	for attr, targets := range r.refs {
		if !strings.Contains(attr, key) || !unknownPath(v, attr) {
			continue
		}
		for _, t := range targets {
			if nb.types[t] == typ {
				out = appendUnique(out, "addr:"+t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// placeBySubnetGroup places databases and caches through their subnet groups.
func (nb *netBuilder) placeBySubnetGroup(rs []*Resource) {
	groups := map[string][]string{}
	for _, r := range rs {
		if r.Type == "aws_db_subnet_group" || r.Type == "aws_elasticache_subnet_group" {
			register(groups, str(valuesOf(r), "name"), r.Address, nb.keys(r, "subnet_ids"))
		}
	}
	for _, r := range rs {
		for _, key := range []string{"db_subnet_group_name", "subnet_group_name"} {
			for _, id := range groups[nb.key(r, key)] {
				if sn := nb.subnetByID[id]; sn != nil {
					sn.Resources = appendUnique(sn.Resources, r.Address)
				}
			}
		}
	}
}

// finish attaches subnets and groups to their VPCs and works out exposure and findings.
func (nb *netBuilder) finish() {
	for _, sn := range nb.subnets {
		vpc := nb.vpcByID[nb.subnetVPC[sn]]
		if vpc == nil {
			continue
		}
		vpc.Subnets = append(vpc.Subnets, sn)
		sn.Public, sn.Reason = subnetExposure(sn, vpc)
	}
	for _, sg := range nb.n.SecurityGroups {
		if vpc := nb.vpcByID[sg.VPC]; vpc != nil {
			vpc.SecurityGroups = append(vpc.SecurityGroups, sg.Address)
			sg.VPC = vpc.Address
		}
		sg.Findings = sgFindings(sg)
	}
	for _, vpc := range nb.n.VPCs {
		sort.Slice(vpc.Subnets, func(i, j int) bool {
			if vpc.Subnets[i].Public != vpc.Subnets[j].Public {
				return vpc.Subnets[i].Public
			}
			return vpc.Subnets[i].Address < vpc.Subnets[j].Address
		})
	}
}

func subnetExposure(s *Subnet, vpc *VPC) (bool, string) {
	var rt *RouteTable
	for _, candidate := range vpc.RouteTables {
		if candidate.Address == s.RouteTable {
			rt = candidate
		}
	}
	how := "its route table"
	if rt == nil {
		for _, candidate := range vpc.RouteTables {
			if candidate.Main {
				rt, how = candidate, "the VPC's main route table"
			}
		}
	}
	if rt == nil {
		return false, "no route table found in the state, so no internet route is known"
	}
	s.RouteTable = rt.Address
	for _, r := range rt.Routes {
		if (r.Destination == "0.0.0.0/0" || r.Destination == "::/0") && r.TargetKind == "internet" {
			return true, fmt.Sprintf("%s sends %s to an internet gateway", how, r.Destination)
		}
	}
	for _, r := range rt.Routes {
		if (r.Destination == "0.0.0.0/0" || r.Destination == "::/0") && r.TargetKind == "nat" {
			return false, fmt.Sprintf("private: %s sends %s through a NAT gateway", how, r.Destination)
		}
	}
	for _, r := range rt.Routes {
		if r.Destination == "::/0" && r.TargetKind == "egress-only" {
			return false, "private: " + how + " sends ::/0 through an egress-only gateway, which allows outbound IPv6 only"
		}
	}
	return false, "private: " + how + " has no internet route"
}

func routeFrom(v map[string]any, idx idIndex) Route {
	r := Route{Destination: firstNonEmpty(str(v, "cidr_block"), str(v, "destination_cidr_block"), str(v, "ipv6_cidr_block"),
		str(v, "destination_ipv6_cidr_block"), str(v, "destination_prefix_list_id"))}
	for _, t := range []struct{ key, kind string }{
		{"nat_gateway_id", "nat"},
		{"gateway_id", "gateway"},
		{"egress_only_gateway_id", "egress-only"},
		{"transit_gateway_id", "transit"},
		{"vpc_peering_connection_id", "peering"},
		{"network_interface_id", "interface"},
		{"vpc_endpoint_id", "endpoint"},
		{"local_gateway_id", "local-gateway"},
		{"carrier_gateway_id", "carrier"},
	} {
		if id := str(v, t.key); id != "" {
			r.Target, r.TargetKind = id, t.kind
			if t.kind == "gateway" {
				switch {
				case strings.HasPrefix(id, "igw-"):
					r.TargetKind = "internet"
				case id == "local":
					r.TargetKind = "local"
				case strings.HasPrefix(id, "vgw-"):
					r.TargetKind = "vpn"
				}
			}
			r.TargetAddress = idx[id]
			break
		}
	}
	return r
}

func sgRuleFrom(v map[string]any, idx idIndex) SGRule {
	proto := firstNonEmpty(str(v, "protocol"), str(v, "ip_protocol"))
	if proto == "" {
		proto = "-1"
	}
	from, to := num(v, "from_port"), num(v, "to_port")
	rule := SGRule{Protocol: protocolName(proto), Ports: portRange(proto, from, to), Description: str(v, "description"), Sources: []string{}}
	rule.Sources = append(rule.Sources, strs(v, "cidr_blocks")...)
	rule.Sources = append(rule.Sources, strs(v, "ipv6_cidr_blocks")...)
	for _, k := range []string{"cidr_ipv4", "cidr_ipv6"} {
		if s := str(v, k); s != "" {
			rule.Sources = append(rule.Sources, s)
		}
	}
	// Prefix lists, like security groups, are shown by address when they're in the state.
	for _, id := range append(strs(v, "prefix_list_ids"), str(v, "prefix_list_id")) {
		if id == "" {
			continue
		}
		if a := idx[id]; a != "" {
			rule.Sources = append(rule.Sources, a)
		} else {
			rule.Sources = append(rule.Sources, id)
		}
	}
	for _, id := range append(strs(v, "security_groups"), str(v, "source_security_group_id"), str(v, "referenced_security_group_id")) {
		if id == "" {
			continue
		}
		if a := idx[id]; a != "" {
			rule.Sources = append(rule.Sources, a)
		} else {
			rule.Sources = append(rule.Sources, id)
		}
	}
	if b, ok := v["self"].(bool); ok && b {
		rule.Sources = append(rule.Sources, "self")
	}
	return rule
}

func protocolName(p string) string {
	switch p {
	case "-1", "all":
		return "all"
	case "6":
		return "tcp"
	case "17":
		return "udp"
	case "1":
		return "icmp"
	}
	return p
}

func portRange(proto string, from, to int) string {
	if proto == "-1" || proto == "all" || (from == 0 && to == 65535) || (from == 0 && to == 0 && (proto == "-1" || proto == "all")) {
		return "all"
	}
	if from == to {
		return strconv.Itoa(from)
	}
	return fmt.Sprintf("%d-%d", from, to)
}

func sgFindings(sg *SecurityGroup) []policy.Finding {
	var out []policy.Finding
	for i, r := range sg.Ingress {
		open := ""
		for _, src := range r.Sources {
			if src == "0.0.0.0/0" || src == "::/0" {
				open = src
			}
		}
		if open == "" {
			continue
		}
		add := func(sev, rule, msg string) {
			out = append(out, policy.Finding{Severity: sev, Rule: rule, Message: msg, Path: "ingress", Statement: i})
		}
		if r.Ports == "all" {
			add(policy.SeverityHigh, "open-all-ports", "Open to the internet ("+open+") on every port")
			continue
		}
		from, to := parsePorts(r.Ports)
		flagged := false
		for port, name := range sensitivePorts {
			if port >= from && port <= to {
				add(policy.SeverityHigh, "open-sensitive-port", fmt.Sprintf("%s (port %d) open to the internet (%s)", name, port, open))
				flagged = true
			}
		}
		if !flagged && (from != to || (from != 80 && from != 443)) {
			add(policy.SeverityMedium, "open-port", fmt.Sprintf("Port %s open to the internet (%s)", r.Ports, open))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Message < out[j].Message })
	return out
}

func parsePorts(p string) (int, int) {
	a, b, found := strings.Cut(p, "-")
	from, _ := strconv.Atoi(a)
	if !found {
		return from, from
	}
	to, _ := strconv.Atoi(b)
	return from, to
}

// idIndex maps provider IDs and ARNs to resource addresses.
type idIndex map[string]string

func newIDIndex(rs []*Resource) idIndex {
	idx := idIndex{}
	for _, r := range rs {
		idx["addr:"+r.Address] = r.Address
		v := valuesOf(r)
		for _, k := range []string{"id", "arn"} {
			if s := str(v, k); s != "" {
				if _, taken := idx[s]; !taken {
					idx[s] = r.Address
				}
			}
		}
	}
	return idx
}

// idsUnder returns string values (and string list items) under attribute names containing
// key, one level of nesting deep (vpc_config, network_configuration and similar blocks).
func idsUnder(v map[string]any, key string) []string {
	var out []string
	var visit func(m map[string]any, depth int)
	visit = func(m map[string]any, depth int) {
		for k, val := range m {
			match := strings.Contains(k, key)
			switch t := val.(type) {
			case string:
				if match && t != "" {
					out = append(out, t)
				}
			case []any:
				for _, item := range t {
					switch it := item.(type) {
					case string:
						if match {
							out = append(out, it)
						}
					case map[string]any:
						if depth < 2 {
							visit(it, depth+1)
						}
					}
				}
			case map[string]any:
				if depth < 2 {
					visit(t, depth+1)
				}
			}
		}
	}
	visit(v, 0)
	return out
}

// endpointService shortens com.amazonaws.us-east-1.ecr.api to ecr.api.
func endpointService(name string) string {
	parts := strings.Split(name, ".")
	if len(parts) > 3 && parts[0] == "com" && parts[1] == "amazonaws" {
		return strings.Join(parts[3:], ".")
	}
	return lastPart(name)
}

// unknownPath is unknown for "attr" or "block.attr": a nested attribute is unknown when its block
// is, or when it is in the block's first item.
func unknownPath(v map[string]any, path string) bool {
	top, rest, nested := strings.Cut(path, ".")
	if !nested || unknown(v, top) {
		return unknown(v, top)
	}
	list, _ := v[top].([]any)
	if len(list) == 0 {
		return false
	}
	item, _ := list[0].(map[string]any)
	return item != nil && unknown(item, rest)
}

// unknown reports whether a plan doesn't know attr's value yet (as opposed to knowing it's null).
func unknown(v map[string]any, attr string) bool {
	raw, present := v[attr]
	return !present || raw == UnknownPlaceholder
}

func valuesOf(r *Resource) map[string]any {
	m, _ := r.Values.(map[string]any)
	return m
}

func str(v map[string]any, key string) string {
	s, _ := v[key].(string)
	if s == SensitivePlaceholder || s == UnknownPlaceholder || s == HiddenPlaceholder {
		return ""
	}
	return s
}

func strs(v map[string]any, key string) []string {
	var out []string
	if list, ok := v[key].([]any); ok {
		for _, item := range list {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func blocks(v map[string]any, key string) []map[string]any {
	var out []map[string]any
	if list, ok := v[key].([]any); ok {
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func num(v map[string]any, key string) int {
	switch t := v[key].(type) {
	case int64:
		return int(t)
	case float64:
		return int(t)
	case int:
		return t
	}
	return 0
}

func boolOf(v map[string]any, key string) bool {
	b, _ := v[key].(bool)
	return b
}

func tagName(v map[string]any) string {
	if tags, ok := v["tags"].(map[string]any); ok {
		if s, ok := tags["Name"].(string); ok {
			return s
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, s := range values {
		if s != "" {
			return s
		}
	}
	return ""
}

func lastPart(s string) string {
	if _, after, ok := strings.CutLast(s, "."); ok {
		return after
	}
	return s
}

func appendUnique(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
