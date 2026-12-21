/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type PersistenceKey string

// Factory is used to create instances of the View interface
type Factory interface {
	// NewView returns an instance of the View interface build using the passed argument.
	NewView(in []byte) (view.View, error)
}

type Options struct {
	Mapping map[string]any
}

func (o *Options) Parse(opts ...Option) error {
	for _, opt := range opts {
		if err := opt(o); err != nil {
			return err
		}
	}

	return nil
}

func (o *Options) Put(k string, v any) {
	if o.Mapping == nil {
		o.Mapping = map[string]any{}
	}
	o.Mapping[k] = v
}

func (o *Options) Get(k string) any {
	if o.Mapping == nil {
		return nil
	}
	return o.Mapping[k]
}

// SQLOpts is the SQL configuration nwo renders into a persistence block of core.yaml.
type SQLOpts struct {
	DataSource string
	// TablePrefix is rendered as tablePrefix of a Postgres persistence; empty selects the
	// driver's default prefix.
	TablePrefix string
	// TLS makes nwo start the Postgres database with TLS and the node verify it with
	// ssl_mode verify-full against TLSRootCertPath, which nwo sets when it generates the
	// configuration. Only Postgres persistences use them.
	TLS             bool
	TLSRootCertPath string
}

type PersistenceOpts struct {
	Type dbdriver.PersistenceType
	SQL  *SQLOpts
}

func (o *Options) PutPersistenceKey(k PersistenceKey) {
	if persistences := o.Get("all_persistence_keys"); persistences != nil {
		o.Put("all_persistence_keys", append(StringList[PersistenceKey](persistences), k))
	} else {
		o.Put("all_persistence_keys", []PersistenceKey{k})
	}
}

// PutPostgresPersistenceName routes the store identified by k to the persistence p. k has the
// form <platform>_<store>, such as "fsc_kvs" for fsc.kvs or "fabric_vault" for the vault of
// every Fabric network of the node. p may name any persistence of the node, not only a
// Postgres one.
func (o *Options) PutPostgresPersistenceName(k PersistenceKey, p dbdriver.PersistenceName) {
	o.PutPersistenceKey(k)

	o.Put(fmt.Sprintf("%s.persistence", k), p)
}

func (o *Options) GetAllPersistenceKeys() []PersistenceKey {
	return StringList[PersistenceKey](o.Get("all_persistence_keys"))
}

func (o *Options) GetPersistenceName(k PersistenceKey) (dbdriver.PersistenceName, bool) {
	if name := o.Get(fmt.Sprintf("%s.persistence", k)); name != nil {
		return asString[dbdriver.PersistenceName](name), true
	}
	return "", false
}

// PutPostgresPersistence adds the Postgres persistence k, or replaces its options.
func (o *Options) PutPostgresPersistence(k dbdriver.PersistenceName, p SQLOpts) {
	if persistences := o.Get("postgres_persistences"); persistences != nil {
		if names := StringList[dbdriver.PersistenceName](persistences); !slices.Contains(names, k) {
			o.Put("postgres_persistences", append(names, k))
		}
	} else {
		o.Put("postgres_persistences", []dbdriver.PersistenceName{k})
	}

	o.Put(fmt.Sprintf("fsc.persistences.%s.persistence.sql", k), p.DataSource)
	o.Put(fmt.Sprintf("fsc.persistences.%s.persistence.tablePrefix", k), p.TablePrefix)
	o.Put(fmt.Sprintf("fsc.persistences.%s.persistence.tls", k), p.TLS)
	o.Put(fmt.Sprintf("fsc.persistences.%s.persistence.tlsRootCertPath", k), p.TLSRootCertPath)
}

func (o *Options) GetPostgresPersistences() map[dbdriver.PersistenceName]*SQLOpts {
	persistences := o.Get("postgres_persistences")
	if persistences == nil {
		return nil
	}
	r := make(map[dbdriver.PersistenceName]*SQLOpts)
	for _, k := range StringList[dbdriver.PersistenceName](persistences) {
		r[k] = o.GetPostgresPersistence(k)
	}
	return r
}

func (o *Options) GetPostgresPersistence(k dbdriver.PersistenceName) *SQLOpts {
	if v := o.Get(fmt.Sprintf("fsc.persistences.%s.persistence.sql", k)); v != nil {
		prefix, _ := o.Get(fmt.Sprintf("fsc.persistences.%s.persistence.tablePrefix", k)).(string)
		tls, _ := o.Get(fmt.Sprintf("fsc.persistences.%s.persistence.tls", k)).(bool)
		caPath, _ := o.Get(fmt.Sprintf("fsc.persistences.%s.persistence.tlsRootCertPath", k)).(string)
		return &SQLOpts{
			DataSource:      v.(string),
			TablePrefix:     prefix,
			TLS:             tls,
			TLSRootCertPath: caPath,
		}
	}
	return nil
}

// asString returns v, a T or the string that cloneOptions turns a T into, as a T.
func asString[T ~string](v any) T {
	if s, ok := v.(T); ok {
		return s
	}
	return T(v.(string))
}

// StringList returns v, a []T or the []any that cloneOptions turns a []T into, as a []T.
// It returns nil when v is nil.
func StringList[T ~string](v any) []T {
	if v == nil {
		return nil
	}
	if l, ok := v.([]T); ok {
		return l
	}
	boxed := v.([]any)
	l := make([]T, len(boxed))
	for i, e := range boxed {
		l[i] = asString[T](e)
	}
	return l
}

func (o *Options) ReplicationFactor() int {
	if f, ok := o.Mapping["Replication"]; ok && f.(int) > 0 {
		return f.(int)
	}
	return 1
}

// TLSReloadInterval returns the fsc.tls.reloadInterval WithTLSReloadInterval set, or 0 when
// none is set, in which case the node never re-reads its TLS certificate and key.
func (o *Options) TLSReloadInterval() time.Duration {
	d, _ := o.Mapping["TLSReloadInterval"].(time.Duration)
	return d
}

// OrganizationKey is the Options key fsc.WithOrganization stores the node's organization
// under. It differs from the key Fabric's WithOrganization uses, which holds another type.
const OrganizationKey = "FSCOrganization"

// Organization returns the organization fsc.WithOrganization set, or "" when none is set.
func (o *Options) Organization() string {
	name, _ := o.Mapping[OrganizationKey].(string)
	return name
}

// LoadBalancer reports whether the node's replicas sit behind a load balancer.
func (o *Options) LoadBalancer() bool {
	lb, _ := o.Mapping["LoadBalancer"].(bool)
	return lb
}

// PublicKeyAlgorithmKey is the Options key fsc.WithPublicKeyAlgorithm stores the node's
// identity key algorithm under.
const PublicKeyAlgorithmKey = "PublicKeyAlgorithm"

// PublicKeyAlgorithm returns the signing-key algorithm fsc.WithPublicKeyAlgorithm set for the
// node's identity, or "" when none is set, in which case cryptogen defaults it to ECDSA.
func (o *Options) PublicKeyAlgorithm() string {
	alg, _ := o.Mapping[PublicKeyAlgorithmKey].(string)
	return alg
}

// IdentityInHSMKey is the Options key fsc.WithIdentityInHSM stores under.
const IdentityInHSMKey = "IdentityInHSM"

// IdentityInHSM reports whether fsc.WithIdentityInHSM put the key of the node's identity in
// an HSM.
func (o *Options) IdentityInHSM() bool {
	v, _ := o.Mapping[IdentityInHSMKey].(bool)
	return v
}

func (o *Options) Aliases() []string {
	return StringList[string](o.Mapping["Aliases"])
}

func (o *Options) AddAlias(alias string) {
	if o.Mapping == nil {
		o.Mapping = map[string]any{}
	}
	o.Mapping["Aliases"] = append(StringList[string](o.Mapping["Aliases"]), alias)
}

type Option func(*Options) error

type FactoryEntry struct {
	//nolint:revive // var-naming: renaming this exported struct field is an API break; see follow-up
	Id   string
	Type string
}

// ResponderEntry is a responder registration of the generated main: Responder and Initiator
// are Go expressions of the two views. ProtocolComponent and ProtocolName are the protocol name
// the registration also binds the responder to, empty for a registration by initiator type only.
type ResponderEntry struct {
	Responder         string
	Initiator         string
	ProtocolComponent string
	ProtocolName      string
}

type SDKEntry struct {
	//nolint:revive // var-naming: renaming this exported struct field is an API break; see follow-up
	Id   string
	Type string
}

// ModuleEntry is a module of the generated main: Type is the module's Go type as
// "<package path>.<name>", Expr its Go expression.
type ModuleEntry struct {
	Type string
	Expr string
}

type Alias struct {
	Original string
	Alias    string
}

type Synthesizer struct {
	Aliases    map[string]Alias `yaml:"Aliases,omitempty"`
	Imports    []string         `yaml:"Imports,omitempty"`
	Factories  []FactoryEntry   `yaml:"Factories,omitempty"`
	SDKs       []SDKEntry       `yaml:"SDKs,omitempty"`
	Modules    []ModuleEntry    `yaml:"Modules,omitempty"`
	Responders []ResponderEntry `yaml:"Responders,omitempty"`
}

type SDKElement struct {
	Type  reflect.Type
	Alias string
}

type Node struct {
	Synthesizer    `yaml:"Synthesizer,omitempty"`
	Name           string   `yaml:"name,omitempty"`
	ExecutablePath string   `yaml:"executablePath,omitempty"`
	Path           string   `yaml:"path,omitempty"`
	Options        *Options `yaml:"options,omitempty"`
}

func NewNode(name string) *Node {
	return &Node{
		Aliases:    map[string]Alias{},
		Imports:    []string{},
		Factories:  []FactoryEntry{},
		Responders: []ResponderEntry{},
		SDKs:       []SDKEntry{},
		Name:       name,
		Options:    &Options{Mapping: map[string]any{}},
	}
}

func NewNodeFromTemplate(name string, template *Node) *Node {
	newNode := &Node{
		Synthesizer: Synthesizer{},
	}
	raw, err := json.Marshal(template)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	err = json.Unmarshal(raw, newNode)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	newNode.Name = name
	newNode.Options = cloneOptions(template.Options)
	return newNode
}

func (n *Node) ReplicaUniqueNames() []string {
	replicationFactor := n.Options.ReplicationFactor()
	names := make([]string, replicationFactor)
	for r := range replicationFactor {
		names[r] = ReplicaUniqueName(n.Name, r)
	}
	return names
}

func (n *Node) ID() string {
	return n.Name
}

// SetExecutable sets the executable path of this node
func (n *Node) SetExecutable(executablePath string) *Node {
	n.ExecutablePath = executablePath

	return n
}

// AddModules adds mods on top of the modules added before. The generated main installs one
// SDK, viewsdk.Compose(n, mods...) of every module added, the first at the bottom: list the
// view module first. A module is rendered as the zero value of its type, by pointer if mods
// holds a pointer. AddModules panics if the node has SDKs added with AddSDK or
// AddSDKWithBase, since two view stacks would bind the same ports.
func (n *Node) AddModules(mods ...driver.Module) *Node {
	if len(mods) == 0 {
		return n
	}
	if len(n.SDKs) != 0 && len(n.Modules) == 0 {
		panic(fmt.Sprintf("node [%s] has SDKs: AddModules cannot add a second view stack", n.Name))
	}
	for _, m := range mods {
		t := reflect.Indirect(reflect.ValueOf(m)).Type()
		n.Modules = append(n.Modules, ModuleEntry{Type: t.PkgPath() + "." + t.Name(), Expr: n.literal(m)})
	}
	exprs := make([]string, len(n.Modules))
	for i, m := range n.Modules {
		exprs[i] = m.Expr
	}
	compose := n.addImport(reflect.TypeFor[viewsdk.Module]().PkgPath()) + ".Compose"
	n.SDKs = []SDKEntry{{Type: compose + "(" + strings.Join(append([]string{"n"}, exprs...), ", ") + ")"}}
	return n
}

// AddSDK adds a reference to the passed SDK. AddSDK expects to find a constructor named
// 'New' followed by the type name of the passed reference. It panics if the node has modules
// (see AddModules).
func (n *Node) AddSDK(sdk driver.SDK) *Node {
	n.noModules()
	sdkType := reflect.Indirect(reflect.ValueOf(sdk)).Type()

	alias := n.addImport(sdkType.PkgPath())
	sdkStr := alias + ".New" + sdkType.Name() + "(n)"

	n.SDKs = append(n.SDKs, SDKEntry{Type: sdkStr})

	return n
}

// AddSDKWithBase adds base with sdks on top, each built with the NewFrom of its package. It
// panics if the node has modules (see AddModules).
func (n *Node) AddSDKWithBase(base driver.SDK, sdks ...driver.SDK) *Node {
	n.noModules()
	elements := make([]SDKElement, len(sdks))

	for idx, sdk := range sdks {
		sdkType := reflect.Indirect(reflect.ValueOf(sdk)).Type()
		alias := n.addImport(sdkType.PkgPath())

		elements[idx] = SDKElement{
			Type:  sdkType,
			Alias: alias,
		}
	}

	// assemble base
	baseType := reflect.Indirect(reflect.ValueOf(base)).Type()
	aliasBase := n.addImport(baseType.PkgPath())
	baseConstruction := fmt.Sprintf("%s.New%s(%s)", aliasBase, baseType.Name(), "n")

	// assemble the sdks recursively, starting from the last
	current := baseConstruction
	for i := range slices.Backward(sdks) {
		current = fmt.Sprintf("%s.NewFrom(%s)", elements[i].Alias, current)
	}
	n.SDKs = append(n.SDKs, SDKEntry{Type: current})
	return n
}

func (n *Node) noModules() {
	if len(n.Modules) != 0 {
		panic(fmt.Sprintf("node [%s] has modules: AddSDK cannot add a second view stack", n.Name))
	}
}

// RegisterViewFactory registers factory under id in the generated main.
func (n *Node) RegisterViewFactory(id string, factory Factory) *Node {
	n.Factories = append(n.Factories, FactoryEntry{Id: id, Type: n.literal(factory)})
	return n
}

// RegisterResponder registers responder in the generated main to answer the sessions of
// initiator's Go type.
func (n *Node) RegisterResponder(responder, initiator view.View) *Node {
	n.Responders = append(n.Responders, ResponderEntry{Responder: n.literal(responder), Initiator: n.literal(initiator)})
	return n
}

// RegisterProtocolResponder registers responder in the generated main like RegisterResponder,
// and also under the protocol name initiator declares, with view.WithProtocol. responder then
// answers the sessions of every initiator that declares that name, such as a type that embeds
// initiator. initiator must implement view.ProtocolView and return a non-empty component and
// name; RegisterProtocolResponder panics otherwise. A name can be registered for one initiator
// type per node only: the generated main fails at startup on a second. A node built at an FSC
// release before v0.28 cannot use it, since that release has no view.WithProtocol.
func (n *Node) RegisterProtocolResponder(responder, initiator view.View) *Node {
	pv, ok := initiator.(view.ProtocolView)
	if !ok {
		panic(fmt.Sprintf("initiator %T does not implement view.ProtocolView", initiator))
	}
	component, name := pv.Protocol()
	if component == "" || name == "" {
		panic(fmt.Sprintf("initiator %T declares the protocol name [%s/%s] with an empty part", initiator, component, name))
	}
	n.Responders = append(n.Responders, ResponderEntry{
		Responder:         n.literal(responder),
		Initiator:         n.literal(initiator),
		ProtocolComponent: component,
		ProtocolName:      name,
	})
	return n
}

// literal returns the Go composite literal of v's type, such as "&alias.Type{}" for a pointer,
// and adds the import of its package.
func (n *Node) literal(v any) string {
	t := reflect.TypeOf(v)
	prefix := ""
	if t.Kind() == reflect.Pointer {
		prefix, t = "&", t.Elem()
	}
	return prefix + n.addImport(t.PkgPath()) + "." + t.Name() + "{}"
}

func (n *Node) AddOptions(opts ...Option) *Node {
	if err := n.Options.Parse(opts...); err != nil {
		panic(err.Error())
	}
	return n
}

func (n *Node) PlatformOpts() *Options {
	return n.Options
}

func (n *Node) Alias(i string) string {
	return n.Aliases[i].Alias
}

func (n *Node) addImport(i string) string {
	index := sort.SearchStrings(n.Imports, i)
	if index < len(n.Imports) && n.Imports[index] == i {
		return n.Aliases[i].Alias
	}

	elements := strings.SplitAfter(i, "/")
	newAlias := elements[len(elements)-1]
	counter := 0
	for _, alias := range n.Aliases {
		if alias.Original == newAlias {
			counter++
		}
	}
	if counter > 0 {
		newAlias += strconv.Itoa(counter)
	}
	n.Aliases[i] = Alias{
		Original: elements[len(elements)-1],
		Alias:    newAlias,
	}

	var imports []string
	imports = append(imports, n.Imports[:index]...)
	imports = append(imports, i)
	imports = append(imports, n.Imports[index:]...)
	n.Imports = imports

	return n.Aliases[i].Alias
}

func cloneOptions(options *Options) *Options {
	// deep clone options using yaml
	b, err := yaml.Marshal(options)
	if err != nil {
		panic(err.Error())
	}
	var clone Options
	err = yaml.Unmarshal(b, &clone)
	if err != nil {
		panic(err.Error())
	}
	return &clone
}

func ReplicaUniqueName(nodeName string, r int) string {
	return fmt.Sprintf("%s.%d", nodeName, r)
}
