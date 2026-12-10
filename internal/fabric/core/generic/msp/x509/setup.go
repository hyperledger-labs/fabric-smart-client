/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"

	"github.com/hyperledger/fabric-lib-go/bccsp"
	"github.com/hyperledger/fabric-lib-go/bccsp/sw"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/x509/pkcs11"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/msp"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

const (
	BCCSPType = "bccsp"
	SignCerts = "signcerts"
)

// errPKCS11NoMLDSA is the sentinel cause of the error GetSigningIdentity
// returns when asked to load an ML-DSA signer cert under a PKCS#11 BCCSP.
// NewProviderWithBCCSPConfig checks for it with errors.Is to bypass its
// verify-only fallback: the refusal is a configuration error, not a reason
// to downgrade to a non-signing identity.
var errPKCS11NoMLDSA = errors.New("PKCS#11 has no ML-DSA support")

// GetSigningIdentity retrieves a signing identity from the passed arguments.
// If keyStorePath is empty, then it is assumed that the key is at mspConfigPath/keystore.
// PKCS#11 has no ML-DSA support, so this refuses an ML-DSA signer cert under
// a PKCS#11 BCCSP before any provider is built.
func GetSigningIdentity(mspConfigPath, keyStorePath, mspID string, bccspConfig *config.BCCSP) (driver.SigningIdentity, error) {
	if bccspConfig != nil && bccspConfig.Default == "PKCS11" {
		if err := refusePKCS11MLDSA(mspConfigPath, mspID); err != nil {
			return nil, err
		}
	}

	mspInstance, err := LoadLocalMSPAt(mspConfigPath, keyStorePath, mspID, BCCSPType, bccspConfig)
	if err != nil {
		return nil, err
	}

	signingIdentity, err := mspInstance.GetDefaultSigningIdentity()
	if err != nil {
		return nil, err
	}

	return signingIdentity, nil
}

// LoadLocalMSPAt loads an MSP whose configuration is stored at 'dir', and whose
// id and type are the passed as arguments.
func LoadLocalMSPAt(dir, keyStorePath, id, mspType string, bccspConfig *config.BCCSP) (msp.MSP, error) {
	if mspType != BCCSPType {
		return nil, errors.Errorf("invalid msp type, expected 'bccsp', got %s", mspType)
	}
	conf, err := msp.GetLocalMspConfig(dir, nil, id)
	if err != nil {
		return nil, err
	}

	cp, _, err := GetBCCSPFromConf(dir, keyStorePath, bccspConfig)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to get bccsp from config [%v]", bccspConfig)
	}

	thisMSP, err := msp.New(&msp.BCCSPNewOpts{Version: localMSPVersion(conf)}, cp)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to create new BCCSPMSP instance at [%s]", dir)
	}
	err = thisMSP.Setup(conf)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to setup the new BCCSPMSP instance at [%s]", dir)
	}
	return thisMSP, nil
}

// LoadVerifyingMSPAt loads a verifying MSP whose configuration is stored at 'dir', and whose
// id and type are the passed as arguments.
func LoadVerifyingMSPAt(dir, id, mspType string) (msp.MSP, error) {
	if mspType != BCCSPType {
		return nil, errors.Errorf("invalid msp type, expected 'bccsp', got %s", mspType)
	}
	conf, err := msp.GetVerifyingMspConfig(dir, id, mspType)
	if err != nil {
		return nil, errors.WithMessagef(err, "could not get msp config from dir [%s]", dir)
	}

	cp, _, err := GetBCCSPFromConf(dir, "", nil)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to get bccsp")
	}

	thisMSP, err := msp.New(&msp.BCCSPNewOpts{Version: localMSPVersion(conf)}, cp)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to create new BCCSPMSP instance at [%s]", dir)
	}
	err = thisMSP.Setup(conf)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to setup the new BCCSPMSP instance at [%s]", dir)
	}
	return thisMSP, nil
}

// localMSPVersion returns the MSP version to load a local MSP folder at:
// MSPv1_0, unless an admin certificate in conf is not ECDSA. MSPv1_0 accepts
// only ECDSA admin certificates, so such a folder loads at MSPv3_0, which
// accepts ML-DSA. Other folders keep MSPv1_0, because later versions enforce
// NodeOUs and reject some folders MSPv1_0 loads. A config or certificate it
// cannot parse yields MSPv1_0, and the MSP setup reports the error.
func localMSPVersion(conf *msppb.MSPConfig) msp.MSPVersion {
	fabricConf := &msppb.FabricMSPConfig{}
	if err := proto.Unmarshal(conf.GetConfig(), fabricConf); err != nil {
		return msp.MSPv1_0
	}
	for _, raw := range fabricConf.GetAdmins() {
		if block, _ := pem.Decode(raw); block != nil {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil && cert.PublicKeyAlgorithm != x509.ECDSA {
				return msp.MSPv3_0
			}
		}
	}
	return msp.MSPv1_0
}

// refusePKCS11MLDSA returns an error if the MSP's signer certificate at dir
// holds an ML-DSA public key, since the PKCS#11 BCCSP cannot import or use
// one.
func refusePKCS11MLDSA(dir, mspID string) error {
	certPEM, err := LoadLocalMSPSignerCert(dir)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return errors.New("bytes are not PEM encoded")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return errors.WithMessage(err, "pem bytes are not cert encoded ")
	}
	if cert.PublicKeyAlgorithm == x509.MLDSA {
		return errors.Wrapf(errPKCS11NoMLDSA, "ML-DSA key for [%s] needs the SW BCCSP", mspID)
	}
	return nil
}

func LoadLocalMSPSignerCert(dir string) ([]byte, error) {
	signCertsPath := filepath.Join(dir, SignCerts)
	signCerts, err := getPemMaterialFromDir(signCertsPath)
	if err != nil {
		return nil, errors.Wrapf(err, "could not load a valid signer certificate from directory %s", signCertsPath)
	}
	if len(signCerts) == 0 {
		return nil, errors.Errorf("could not load a valid signer certificate from directory %s: no PEM content found", signCertsPath)
	}
	return signCerts[0], nil
}

// GetBCCSPFromConf returns a BCCSP instance and its relative key store from the passed configuration.
// If no configuration is passed, the default one is used, namely the `SW` provider.
func GetBCCSPFromConf(dir, keyStorePath string, conf *config.BCCSP) (bccsp.BCCSP, bccsp.KeyStore, error) {
	if len(keyStorePath) == 0 {
		keyStorePath = filepath.Join(dir, "keystore")
	}
	if conf == nil {
		return GetSWBCCSP(keyStorePath)
	}

	switch conf.Default {
	case "SW":
		return GetSWBCCSP(keyStorePath)
	case "PKCS11":
		return GetPKCS11BCCSP(conf)
	default:
		return nil, nil, errors.Errorf("invalid config.BCCSP.Default.%s", conf.Default)
	}
}

// GetPKCS11BCCSP returns a new instance of the HSM-based BCCSP
func GetPKCS11BCCSP(conf *config.BCCSP) (bccsp.BCCSP, bccsp.KeyStore, error) {
	if conf.PKCS11 == nil {
		return nil, nil, errors.New("invalid config.BCCSP.PKCS11. missing configuration")
	}

	p11Opts := conf.PKCS11
	ks := sw.NewDummyKeyStore()
	opts := ToPKCS11OptsOpts(p11Opts)
	csp, err := pkcs11.NewProvider(*opts, ks, skiMapper(*p11Opts))

	return csp, ks, err
}

func skiMapper(p11Opts config.PKCS11) func([]byte) []byte {
	keyMap := map[string]string{}
	for _, k := range p11Opts.KeyIDs {
		keyMap[k.SKI] = k.ID
	}

	return func(ski []byte) []byte {
		keyID := hex.EncodeToString(ski)
		if id, ok := keyMap[keyID]; ok {
			return []byte(id)
		}
		if p11Opts.AltID != "" {
			return []byte(p11Opts.AltID)
		}
		return ski
	}
}

// GetSWBCCSP returns a new instance of the software-based BCCSP
func GetSWBCCSP(dir string) (bccsp.BCCSP, bccsp.KeyStore, error) {
	ks, err := sw.NewFileBasedKeyStore(nil, dir, true)
	if err != nil {
		return nil, nil, err
	}
	cryptoProvider, err := sw.NewDefaultSecurityLevelWithKeystore(ks)
	if err != nil {
		return nil, nil, err
	}
	return cryptoProvider, ks, nil
}

func GetEnrollmentID(id []byte) (string, error) {
	si := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(id, si)
	if err != nil {
		return "", errors.Wrap(err, "failed to unmarshal to msp.SerializedIdentity{}")
	}
	block, _ := pem.Decode(si.IdBytes)
	if block == nil {
		return "", errors.New("bytes are not PEM encoded")
	}
	switch block.Type {
	case "CERTIFICATE":
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", errors.WithMessage(err, "pem bytes are not cert encoded ")
		}
		return cert.Subject.CommonName, nil
	default:
		return "", errors.Errorf("bad block type %s, expected CERTIFICATE", block.Type)
	}
}

func GetRevocationHandle(id []byte) ([]byte, error) {
	si := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(id, si)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal to msp.SerializedIdentity{}")
	}
	block, _ := pem.Decode(si.IdBytes)
	if block == nil {
		return nil, errors.New("bytes are not PEM encoded")
	}
	switch block.Type {
	case "CERTIFICATE":
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errors.WithMessage(err, "pem bytes are not cert encoded ")
		}
		encoded, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
		if err != nil {
			return nil, errors.WithMessage(err, "Failed to marshal PKI public key")
		}
		h := sha256.Sum256(encoded)
		return []byte(base64.StdEncoding.EncodeToString(h[:])), nil
	default:
		return nil, errors.Errorf("bad block type %s, expected CERTIFICATE", block.Type)
	}
}

func getPemMaterialFromDir(dir string) ([][]byte, error) {
	_, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return nil, err
	}

	content := make([][]byte, 0)
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, errors.Wrapf(err, "could not read directory %s", dir)
	}

	for _, f := range files {
		fullName := filepath.Join(dir, f.Name())
		f, err := os.Stat(fullName)
		if err != nil {
			continue
		}
		if f.IsDir() {
			continue
		}
		item, err := readPemFile(fullName)
		if err != nil {
			continue
		}
		content = append(content, item)
	}

	return content, nil
}
