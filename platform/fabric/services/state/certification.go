/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

const (
	certificationType      string = "CertificationType"
	certification          string = "Certification"
	chaincodeCertification string = "ChaincodesCertification"
	certificationFnc       string = "state_certification"
)

type txTransientStore interface {
	SetTransient(key string, raw []byte) error
	GetTransient(key string) []byte
}

// setCertificationType marks tx as certified by chaincode.
func setCertificationType(tx txTransientStore) error {
	if err := tx.SetTransient(certificationType, []byte(chaincodeCertification)); err != nil {
		return errors.Wrap(err, "failed appending certification type")
	}
	return nil
}

// checkChaincodeCertified fails unless tx is marked as certified by chaincode.
func checkChaincodeCertified(tx txTransientStore) error {
	typ := string(tx.GetTransient(certificationType))
	switch typ {
	case chaincodeCertification:
		return nil
	case "":
		return errors.New("no certification type found")
	default:
		return errors.Errorf("certification type [%s] not recognized", typ)
	}
}

func setCertification(tx txTransientStore, id string, value []byte) error {
	k, err := certificationKey(id)
	if err != nil {
		return errors.Wrap(err, "failed creating certification composite key")
	}
	if err := tx.SetTransient(k, value); err != nil {
		return errors.Wrap(err, "failed appending certification type")
	}

	return nil
}

func getCertification(tx txTransientStore, id string) ([]byte, error) {
	k, err := certificationKey(id)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating certification composite key")
	}
	t := tx.GetTransient(k)
	if len(t) == 0 {
		return nil, errors.New("no certification found")
	}

	return t, nil
}

func certificationKey(key string) (string, error) {
	prefix, attrs, err := fabric.SplitCompositeKey(key)
	if err != nil {
		return "", err
	}
	elems := append([]string{prefix}, attrs...)
	return kvs.CreateCompositeKey(certification, elems)
}

// Certifier verifies and (on the default path) produces certification for input
// states. A transaction on a network that Fabric's own driver runs always uses
// the certifier that verifies chaincode endorsements. On a network of another
// driver, a node uses the Certifier registered as a service or, if none is
// registered, the chaincode one. A platform can register a [TrustedReadCertifier],
// which trusts the vault's committed read.
type Certifier interface {
	// CertifyInput certifies the input state id of n.
	CertifyInput(ctx context.Context, n *Namespace, id string) error
	// VerifyInputCertificationAt verifies the certification of the input at index of
	// n, whose key is key.
	VerifyInputCertificationAt(ctx context.Context, n *Namespace, index int, key string) error
}

// resolveCertifier returns the certifier of the transaction's network: chaincodeCertifier
// for a network that Fabric's own driver runs, whatever is registered, so that a node that
// also runs another platform still checks the endorsements of its Fabric inputs. For a
// network of another driver it returns the Certifier registered on the transaction's
// service provider, falling back to chaincodeCertifier when none is registered. A
// transaction without a network service also gets chaincodeCertifier.
func (n *Namespace) resolveCertifier() Certifier {
	if fns := n.tx.FabricNetworkService(); fns == nil || fns.ConfigService().DriverName() == fabric.DriverName {
		return &chaincodeCertifier{}
	}
	// n.tx.ServiceProvider may be nil in unit tests; guard so resolution degrades to the
	// default rather than panicking.
	if n.tx.ServiceProvider != nil {
		if s, err := n.tx.GetService(reflect.TypeFor[Certifier]()); err == nil {
			if c, ok := s.(Certifier); ok {
				return c
			}
		}
	}
	return &chaincodeCertifier{}
}

// VerifyInputCertificationAt verifies the certification of the input at index, whose key is
// key, with the [Certifier] the node uses.
func (n *Namespace) VerifyInputCertificationAt(ctx context.Context, index int, key string) error {
	return n.resolveCertifier().VerifyInputCertificationAt(ctx, n, index, key)
}

func (n *Namespace) certifyInput(ctx context.Context, id string) error {
	return n.resolveCertifier().CertifyInput(ctx, n, id)
}

// chaincodeCertifier is the default (Fabric) certifier. It certifies input states
// by invoking the generic state query chaincode and verifying peer endorsements.
type chaincodeCertifier struct{}

func (*chaincodeCertifier) VerifyInputCertificationAt(ctx context.Context, n *Namespace, index int, key string) error {
	if err := checkChaincodeCertified(n.tx); err != nil {
		return err
	}
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}
	id, err := rwSet.GetReadKeyAt(n.namespace(), index)
	if err != nil {
		return errors.Wrapf(err, "failed getting state [%s, %d]", n.namespace(), index)
	}

	raw, err := getCertification(n.tx, id)
	if err != nil {
		return errors.Wrapf(err, "failed setting certification from [%s, %d]", n.namespace(), index)
	}

	// raw is an envelope, it must be signed by enough endorsers
	cn, cv := n.tx.Chaincode()
	_, ch, err := fabric.GetChannel(n.tx.ServiceProvider, n.tx.Network(), n.tx.Channel())
	if err != nil {
		return errors.Wrapf(err, "failed getting channel [%s:%s]", n.tx.Network(), n.tx.Channel())
	}
	chaincode := ch.Chaincode(cn)
	if chaincode == nil {
		return errors.Errorf("fabric chaincode %s not found", cn)
	}
	endorsers, err := chaincode.Discover().Call(ctx)
	if err != nil {
		return errors.Wrapf(err, "failed asking endorsers for to [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}
	// The certification belongs to the network of the transaction it certifies.
	certTx, err := endorser.NewTransactionFromEnvelopeBytes(ctx, n.tx.ServiceProvider, raw, fabric.WithNetwork(n.tx.Network()))
	if err != nil {
		return errors.Wrapf(err, "failed parsing certification [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}

	// Check input
	fn, params := certTx.FunctionAndParameters()
	if fn != certificationFnc || len(params) != 2 || params[0] != key || params[1] != n.tx.ID() {
		return errors.Errorf("invalid certification, expected [%s,%s,%s], got [%s,%v]", certificationFnc, key, n.tx.ID(), fn, params)
	}

	// Check endorsements
	if err := certTx.HasBeenEndorsedBy(fabric.DiscoveredIdentities(endorsers)...); err != nil {
		return errors.Wrapf(err, "failed validating certification [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}

	// Extract the content
	rws, err := certTx.RWSet(ctx)
	if err != nil {
		return errors.Wrapf(err, "failed getting rws [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}
	defer certTx.Close()
	k, v, err := rws.GetWriteAt(n.namespace(), 0)
	if err != nil {
		return errors.Wrapf(err, "failed getting rws write at 0 [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}
	if k != key {
		return errors.Errorf("invalid certification, expected key [%s], got [%s]", key, k)
	}
	// The certified value holds only at the version this transaction reads the key at.
	// vault.Equal treats an absent version and the zero version as equal: a read of a key
	// the local vault does not hold has no version, while a read decoded from a Fabric
	// rwset has the zero version.
	version, err := rwSet.GetReadVersion(n.namespace(), key)
	if err != nil {
		return errors.Wrapf(err, "failed getting read version of [%s]", key)
	}
	certVersion, err := rws.GetReadVersion(n.namespace(), key)
	if err != nil {
		return errors.Wrapf(err, "failed getting certified read version of [%s]", key)
	}
	if !vault.Equal(version, certVersion) {
		return errors.Errorf("invalid certification, expected version [%x] for [%s], got [%x]", version, key, certVersion)
	}
	n.certifiedInputs[k] = v

	return nil
}

func (*chaincodeCertifier) CertifyInput(ctx context.Context, n *Namespace, id string) error {
	if err := checkChaincodeCertified(n.tx); err != nil {
		return err
	}
	// Invoke chaincode
	cn, cv := n.tx.Chaincode()
	fns, ch, err := fabric.GetChannel(n.tx.ServiceProvider, n.tx.Network(), n.tx.Channel())
	if err != nil {
		return errors.Wrapf(err, "failed getting channel [%s:%s]", n.tx.Network(), n.tx.Channel())
	}
	chaincode := ch.Chaincode(cn)
	if chaincode == nil {
		return errors.Errorf("fabric chaincode %s not found", cn)
	}
	env, err := chaincode.Endorse(certificationFnc, id, n.tx.ID()).WithInvokerIdentity(
		fns.IdentityProvider().DefaultIdentity(),
	).Call(ctx)
	if err != nil {
		return errors.Wrapf(err, "failed asking certification to [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}
	rawEnv, err := env.Bytes()
	if err != nil {
		return errors.Wrapf(err, "failed marshalling tx env [%s,%s,%s] for [%s]", n.tx.Channel(), cn, cv, id)
	}
	if err := setCertification(n.tx, id, rawEnv); err != nil {
		return errors.Wrapf(err, "failed setting certification from [%s,%s,%s] of [%s]", n.tx.Channel(), cn, cv, id)
	}
	return nil
}

// TrustedReadCertifier certifies inputs by trusting the vault's committed read
// instead of verifying chaincode endorsements. It suits nodes whose vault reads are
// already authoritative, so no per-input endorsement proof is needed. It is opt-in:
// a platform registers it as the Certifier service. CertifyInput does nothing.
// VerifyInputCertificationAt re-reads the committed value of the input, fails if there
// is none, and for a state hidden as a whole checks the value against its preimage.
type TrustedReadCertifier struct{}

// CertifyInput does nothing and returns nil.
func (*TrustedReadCertifier) CertifyInput(_ context.Context, _ *Namespace, _ string) error {
	return nil
}

// VerifyInputCertificationAt checks that the input at index of n, whose key is key, has a
// committed value and, for a state hidden as a whole, that the value matches its preimage.
func (*TrustedReadCertifier) VerifyInputCertificationAt(ctx context.Context, n *Namespace, index int, key string) error {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}
	_, committed, err := rwSet.GetReadAt(ctx, n.namespace(), index)
	if err != nil {
		return errors.Wrapf(err, "failed reading committed state [%s, %d]", n.namespace(), index)
	}
	if len(committed) == 0 {
		return errors.Errorf("no committed value for [%s, %s]", n.namespace(), key)
	}

	mapping, err := n.getInputMapping(ctx, n.namespace(), key, true)
	if err != nil {
		return errors.Wrapf(err, "failed getting field mapping [%s, %s]", n.namespace(), key)
	}

	// Whole-state hiding: the committed value is sha256(preimage).
	if _, err := rootPreimage(committed, mapping); err != nil {
		return errors.Wrapf(err, "hash mismatch for [%s, %s]", n.namespace(), key)
	}

	// Field-level hiding: the committed value IS the marshaled state (the hidden field is
	// already hashed in place). Integrity of []byte hash fields is enforced by unmarshalTags
	// during State() (recompute + compare against the committed hash; a missing or tampered
	// preimage errors there). String hash fields are rejected at (un)marshal time, so no
	// unverified hiding mode reaches this point. Here we only confirm the state is committed
	// (checked above).
	return nil
}
