/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix_test

import (
	"context"
	"slices"
	"testing"

	"github.com/IBM/idemix/bccsp/types"
	idemixmsp "github.com/IBM/idemix/msp"
	"github.com/IBM/idemix/msp/config"
	"github.com/IBM/mathlib"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/protoadapt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/idemix"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

func TestProvider(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))

	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)
	require.NotNil(t, p)
}

func newSignerInfo(tb testing.TB) driver.SignerInfoStore {
	tb.Helper()
	s, err := memory.NewDriver().NewSignerInfo(tb.Context(), driver.StoreSpec{})
	require.NoError(tb, err)
	return s
}

func newAuditInfo(tb testing.TB) driver.AuditInfoStore {
	tb.Helper()
	s, err := memory.NewDriver().NewAuditInfo(tb.Context(), driver.StoreSpec{})
	require.NoError(tb, err)
	return s
}

func newKVS(tb testing.TB) driver.KeyValueStore {
	tb.Helper()
	s, err := memory.NewDriver().NewKVS(tb.Context(), driver.StoreSpec{})
	require.NoError(tb, err)
	return s
}

func TestIdentityStandard(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))

	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)
	require.NotNil(t, p)

	id, audit, err := p.Identity(t.Context())
	require.NoError(t, err)
	require.NotNil(t, id)
	require.Nil(t, audit)

	signer, err := p.DeserializeSigner(id)
	require.NoError(t, err)
	verifier, err := p.DeserializeVerifier(id)
	require.NoError(t, err)

	sigma, err := signer.Sign([]byte("hello world!!!"))
	require.NoError(t, err)
	require.NoError(t, verifier.Verify([]byte("hello world!!!"), sigma))
}

// curveCases are the MSPs under testdata/curves, copied from
// msp/testdata/curves/{dlog,aries} of github.com/IBM/idemix v0.4.0 (generated
// by idemixgen): dlog on each mathlib curve and Aries on BLS12-381. channel
// marks those an Idemix MSP verifies when set up from the config without
// signer and curve, as configtxgen writes it into a channel configuration.
var curveCases = []struct {
	dir     string
	channel bool
}{
	{"FP256BN_AMCL", true},
	{"BN254", false},
	{"FP256BN_AMCL_MIRACL", false},
	{"BLS12_377_GURVY", false},
	{"BLS12_381_GURVY", false},
	{"BLS12_381", false},
	{"BLS12_381_BBS", false},
	{"BLS12_381_BBS_GURVY", false},
	{"aries/BLS12_381_BBS", true},
	{"aries/BLS12_381_BBS_GURVY", true},
}

// newCurveProvider returns the provider of the MSP in testdata/curves/dir and
// its config.
func newCurveProvider(tb testing.TB, dir string) (*idemix.Provider, *msppb.MSPConfig) {
	tb.Helper()
	kvss, err := kvs.New(newKVS(tb), "", kvs.DefaultCacheSize)
	require.NoError(tb, err)
	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(tb), newSignerInfo(tb))
	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/curves/"+dir, nil, "idemix", "idemix")
	require.NoError(tb, err)
	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(tb, err)
	return p, mspConfig
}

// The provider loads every MSP of curveCases and signs and verifies with it.
// An idemix v0.4.0 MSP set up from the config with the curve named, as a
// channel configuration that names it holds it, verifies the signature too;
// where channel is set, so does one without the curve.
func TestProvider_Curves(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	for _, tc := range curveCases { //nolint:paralleltest // idemix key import races inside fabric-amcl
		t.Run(tc.dir, func(t *testing.T) {
			p, mspConfig := newCurveProvider(t, tc.dir)

			id, _, err := p.Identity(t.Context())
			require.NoError(t, err)
			signer, err := p.DeserializeSigner(id)
			require.NoError(t, err)
			verifier, err := p.DeserializeVerifier(id)
			require.NoError(t, err)
			sigma, err := signer.Sign([]byte("hello world!!!"))
			require.NoError(t, err)
			require.NoError(t, verifier.Verify([]byte("hello world!!!"), sigma))

			// The channel's view of the MSP: its config without signer, with
			// the curve if the channel configuration names one.
			var conf config.IdemixMSPConfig
			require.NoError(t, proto.Unmarshal(mspConfig.Config, protoadapt.MessageV2Of(&conf)))
			named := conf.CurveId
			require.NotEmpty(t, named)
			verifyOnChannel := func(curveID string) {
				conf.Signer, conf.CurveId = nil, curveID
				raw, err := proto.Marshal(protoadapt.MessageV2Of(&conf))
				require.NoError(t, err)
				channelMSP, err := idemixmsp.NewIdemixMsp(idemixmsp.MSPv1_3)
				require.NoError(t, err)
				require.NoError(t, channelMSP.Setup(&msppb.MSPConfig{Type: mspConfig.Type, Config: raw}))
				channelID, err := channelMSP.DeserializeIdentity(id)
				require.NoError(t, err)
				require.NoError(t, channelMSP.Validate(channelID))
				require.NoError(t, channelID.Verify([]byte("hello world!!!"), sigma))
			}
			verifyOnChannel(named)
			if tc.channel {
				verifyOnChannel("")
			}
		})
	}
}

func TestProvider_DeserializeSigner(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))

	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/sameissuer/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)
	require.NotNil(t, p)

	mspConfig, err = msp.GetLocalMspConfigWithType("./testdata/sameissuer/idemix2", nil, "idemix", "idemix")
	require.NoError(t, err)
	p2, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)
	require.NotNil(t, p2)

	id, _, err := p.Identity(t.Context())
	require.NoError(t, err)

	id2, _, err := p2.Identity(t.Context())
	require.NoError(t, err)

	// This must work
	signer, err := p.DeserializeSigner(id)
	require.NoError(t, err)
	verifier, err := p.DeserializeVerifier(id)
	require.NoError(t, err)
	msg := []byte("Hello World!!!")
	sigma, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sigma))

	// Try to deserialize id2 with provider for id, must fail
	_, err = p.DeserializeSigner(id2)
	require.Error(t, err)
	_, err = p.DeserializeVerifier(id2)
	require.NoError(t, err)

	// this must work
	des := sig.NewMultiplexDeserializer()
	des.AddDeserializer(p)
	des.AddDeserializer(p2)
	signer, err = des.DeserializeSigner(id)
	require.NoError(t, err)
	verifier, err = des.DeserializeVerifier(id)
	require.NoError(t, err)
	sigma, err = signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sigma))
}

func TestProvider_IdentityManagerMethods(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))

	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)
	require.NotNil(t, p)

	require.NotEmpty(t, p.String())

	id, _, err := p.Identity(t.Context())
	require.NoError(t, err)

	_, err = p.DeserializeVerifier(id)
	require.NoError(t, err)

	info, err := p.Info(id, nil)
	require.NoError(t, err)
	require.NotEmpty(t, info)
}

// A pseudonym deserializes only under the MSP ID of its provider: relabelled
// with another MSP ID it is refused, although its credential is valid.
func TestProvider_DeserializeRefusesOtherMSPID(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t)))
	require.NoError(t, err)

	id, _, err := p.Identity(t.Context())
	require.NoError(t, err)
	_, err = p.DeserializeVerifier(id)
	require.NoError(t, err)

	si := &msppb.SerializedIdentity{}
	require.NoError(t, proto.Unmarshal(id, si))
	si.Mspid = "Org1MSP"
	relabelled, err := proto.Marshal(si)
	require.NoError(t, err)
	_, err = p.DeserializeVerifier(relabelled)
	require.ErrorContains(t, err, "expected MSP ID [idemix], got [Org1MSP]")
	_, err = p.DeserializeSigner(relabelled)
	require.Error(t, err)
}

// An identity whose credential revocation information was signed by another
// revocation key than the one in the MSP configuration does not verify.
func TestProvider_RejectsOtherRevocationKey(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	other, err := msp.GetLocalMspConfigWithType("./testdata/sameissuer/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	conf, otherConf := &config.IdemixMSPConfig{}, &config.IdemixMSPConfig{}
	require.NoError(t, proto.Unmarshal(mspConfig.Config, protoadapt.MessageV2Of(conf)))
	require.NoError(t, proto.Unmarshal(other.Config, protoadapt.MessageV2Of(otherConf)))
	require.NotEqual(t, conf.RevocationPk, otherConf.RevocationPk)
	conf.RevocationPk = otherConf.RevocationPk
	mspConfig.Config, err = proto.Marshal(protoadapt.MessageV2Of(conf))
	require.NoError(t, err)

	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t)))
	require.NoError(t, err)
	id, _, err := p.Identity(t.Context())
	require.NoError(t, err)
	_, err = p.DeserializeVerifier(id)
	require.ErrorContains(t, err, "revocation epoch public key: epochPKSig invalid")
}

func TestNewProvider_Errors(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))
	validConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	// testdata/idemix2 holds another user of the same issuer.
	otherConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix2", nil, "idemix", "idemix")
	require.NoError(t, err)

	t.Run("verifies and signs standard", func(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
		p, err := idemix.NewProviderWithKVS(validConfig, kvss, sigService)
		require.NoError(t, err)
		require.Equal(t, types.ExpectStandard, p.VerType)
		_, audit, err := p.Identity(t.Context())
		require.NoError(t, err)
		require.Nil(t, audit, "standard signatures carry no audit info")
	})

	cryptoProvider, err := idemix.NewBCCSP(math.FP256BN_AMCL)
	require.NoError(t, err)

	var conf, otherConf config.IdemixMSPConfig
	require.NoError(t, proto.Unmarshal(validConfig.Config, protoadapt.MessageV2Of(&conf)))
	require.NoError(t, proto.Unmarshal(otherConfig.Config, protoadapt.MessageV2Of(&otherConf)))

	// mutated returns an MSPConfig holding a copy of conf with mutate applied.
	mutated := func(mutate func(*config.IdemixMSPConfig)) *msppb.MSPConfig {
		c := proto.Clone(&conf).(*config.IdemixMSPConfig)
		mutate(c)
		raw, err := proto.Marshal(protoadapt.MessageV2Of(c))
		require.NoError(t, err)
		return &msppb.MSPConfig{Config: raw}
	}

	tests := []struct {
		name    string
		conf    *msppb.MSPConfig
		wantErr string
	}{
		{
			name:    "nil conf",
			conf:    nil,
			wantErr: "setup error: nil conf reference",
		},
		{
			name:    "unparseable config",
			conf:    &msppb.MSPConfig{Config: []byte("invalid-proto")},
			wantErr: "failed unmarshalling idemix provider config",
		},
		{
			name:    "corrupted issuer public key",
			conf:    mutated(func(c *config.IdemixMSPConfig) { c.Ipk = []byte("corrupted-ipk") }),
			wantErr: "failed to unmarshal issuer public key",
		},
		{
			name:    "corrupted revocation public key",
			conf:    mutated(func(c *config.IdemixMSPConfig) { c.RevocationPk = []byte("corrupted-rev-pk") }),
			wantErr: "failed to import revocation public key",
		},
		{
			name:    "missing signer",
			conf:    mutated(func(c *config.IdemixMSPConfig) { c.Signer = nil }),
			wantErr: "no signer information found",
		},
		{
			name: "corrupted signer secret key",
			conf: mutated(func(c *config.IdemixMSPConfig) {
				c.Signer = &config.IdemixMSPSignerConfig{Sk: []byte("corrupted-sk"), Cred: conf.Signer.Cred}
			}),
			wantErr: "failed importing signer secret key",
		},
		{
			name: "corrupted credential",
			conf: mutated(func(c *config.IdemixMSPConfig) {
				c.Signer = &config.IdemixMSPSignerConfig{Sk: conf.Signer.Sk, Cred: []byte("corrupted-cred")}
			}),
			wantErr: "credential is not cryptographically valid",
		},
		{
			name: "credential of another user",
			conf: mutated(func(c *config.IdemixMSPConfig) {
				c.Signer = proto.Clone(otherConf.Signer).(*config.IdemixMSPSignerConfig)
				c.Signer.Sk = conf.Signer.Sk
			}),
			wantErr: "credential is not cryptographically valid",
		},
	}
	for _, tc := range tests { //nolint:paralleltest // idemix key import races inside fabric-amcl
		t.Run(tc.name, func(t *testing.T) {
			p, err := idemix.NewProvider(tc.conf, sigService, cryptoProvider)
			require.ErrorContains(t, err, tc.wantErr)
			require.Nil(t, p)
		})
	}

	t.Run("credential rejected without an error", func(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
		p, err := idemix.NewProvider(validConfig, sigService, rejectingVerifier{cryptoProvider})
		require.EqualError(t, err, "credential is not cryptographically valid")
		require.Nil(t, p)
	})

	for name, tc := range map[string]struct { //nolint:paralleltest // idemix key import races inside fabric-amcl
		conf    *msppb.MSPConfig
		wantErr string
	}{
		"WithKVS nil conf":           {nil, "setup error: nil conf reference"},
		"WithKVS unparseable config": {&msppb.MSPConfig{Config: []byte("invalid-proto")}, "failed unmarshalling idemix provider config"},
		"WithKVS unknown curve":      {mutated(func(c *config.IdemixMSPConfig) { c.CurveId = "NOPE" }), "unsupported curve [NOPE]"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := idemix.NewProviderWithKVS(tc.conf, kvss, sigService)
			require.ErrorContains(t, err, tc.wantErr)
			require.Nil(t, p)
		})
	}

	// Panurus appends a curve to math.Curves that math.CurveIDToString does
	// not know; an unknown curve name must still give an error, not a panic.
	t.Run("WithKVS unknown curve with an appended curve", func(t *testing.T) { //nolint:paralleltest // replaces math.Curves
		curves := math.Curves
		math.Curves = append(slices.Clip(curves), curves[0])
		t.Cleanup(func() { math.Curves = curves })
		p, err := idemix.NewProviderWithKVS(mutated(func(c *config.IdemixMSPConfig) { c.CurveId = "NOPE" }), kvss, sigService)
		require.ErrorContains(t, err, "unsupported curve [NOPE]")
		require.Nil(t, p)
	})
}

// rejectingVerifier reports every signature and credential as invalid,
// without an error.
type rejectingVerifier struct{ types.BCCSP }

func (rejectingVerifier) Verify(types.Key, []byte, []byte, types.SignerOpts) (bool, error) {
	return false, nil
}

func TestProvider_Remote(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))
	validConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	cryptoProvider, err := idemix.NewBCCSP(math.FP256BN_AMCL)
	require.NoError(t, err)

	var conf config.IdemixMSPConfig
	require.NoError(t, proto.Unmarshal(validConfig.Config, protoadapt.MessageV2Of(&conf)))

	remoteConf := proto.Clone(&conf).(*config.IdemixMSPConfig)
	remoteConf.Signer = &config.IdemixMSPSignerConfig{
		EnrollmentId: "remote-user",
	}
	raw, err := proto.Marshal(protoadapt.MessageV2Of(remoteConf))
	require.NoError(t, err)

	pRemote, err := idemix.NewProvider(&msppb.MSPConfig{Config: raw}, sigService, cryptoProvider)
	require.NoError(t, err)

	_, _, err = pRemote.Identity(t.Context())
	require.ErrorContains(t, err, "failed deriving nym")
}

func TestProvider_Identity_MockSigner(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	// Mock SignerService registration failure
	mockSigService := &mock.SignerService{}
	mockSigService.RegisterEphemeralSignerReturns(errors.New("mock register failure"))
	pWithMock, err := idemix.NewProviderWithKVS(mspConfig, kvss, mockSigService)
	require.NoError(t, err)

	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "caller")
	_, _, err = pWithMock.Identity(ctx)
	require.ErrorContains(t, err, "mock register failure")
	registerCtx, _, _, _ := mockSigService.RegisterEphemeralSignerArgsForCall(0)
	require.Equal(t, "caller", registerCtx.Value(key{}), "the signer is registered under the caller's context")
	require.Zero(t, mockSigService.RegisterSignerCallCount(), "a pseudonym's signer is ephemeral")
}

func TestProvider_DeserializeErrors(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))
	mspConfig, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	p, err := idemix.NewProviderWithKVS(mspConfig, kvss, sigService)
	require.NoError(t, err)

	validID, _, err := p.Identity(t.Context())
	require.NoError(t, err)

	for _, tc := range malformedIdentities(t, validID) { //nolint:paralleltest // idemix key import races inside fabric-amcl
		t.Run("DeserializeVerifier rejects "+tc.name, func(t *testing.T) {
			_, err := p.DeserializeVerifier(tc.raw)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}

	// Provider.Info error paths
	_, err = p.Info([]byte("garbage"), nil)
	require.ErrorContains(t, err, "failed to unmarshal to msp.SerializedIdentity{}")

	// DeserializeSigner with missing nym key in KVS
	kvssSame1, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	// A separately named store: newKVS(t) twice would share one in-memory database.
	s2, err := memory.NewDriver().NewKVS(t.Context(), driver.StoreSpec{Scope: []string{"isolateddb"}})
	require.NoError(t, err)
	kvssSame2, err := kvs.New(s2, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sameConfig, err := msp.GetLocalMspConfigWithType("./testdata/sameissuer/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)

	pSame1, err := idemix.NewProviderWithKVS(sameConfig, kvssSame1, sigService)
	require.NoError(t, err)
	pSame2, err := idemix.NewProviderWithKVS(sameConfig, kvssSame2, sigService)
	require.NoError(t, err)

	idFrom2, _, err := pSame2.Identity(t.Context())
	require.NoError(t, err)

	// pSame2's identity has nym key stored in kvssSame2, not in kvssSame1 (pSame1's KVS)
	_, err = pSame1.DeserializeSigner(idFrom2)
	require.ErrorContains(t, err, "cannot find nym secret key")
}
