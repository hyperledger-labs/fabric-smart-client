# Signature schemes and post-quantum cryptography

FSC signs and verifies with ECDSA and with ML-DSA, the post-quantum signature
scheme of FIPS 204. Its TLS connections offer hybrid post-quantum key exchanges.
This page describes which identities and connections support which scheme, and
on which networks ML-DSA can be used.

## Signatures

The key decides the scheme. FSC signs with the type of the key it loads and
verifies with the type of the key in the certificate. No configuration key
selects the scheme. ECDSA is the default, and ML-DSA is supported next to it in
all three parameter sets: ML-DSA-44, ML-DSA-65 and ML-DSA-87.

Every signature FSC makes or checks goes through BCCSP, the software provider of
`fabric-lib-go` v1.1.6, by way of `platform/view/services/sig`.

- ECDSA signatures are DER encoded, low-S, and computed over SHA-256 for every
  curve.
- ML-DSA is the pure variant with an empty context: it signs the full message,
  with no pre-hash. Its signatures interoperate with the BCCSP of
  `fabric-lib-go` and with [Panurus](https://github.com/LFDT-Panurus/panurus).

Idemix identities are pairing-based and are not post-quantum. ECDSA identities
are not post-quantum either.

A node's Idemix MSP takes its scheme from the key material, dlog or Aries
(BBS+), and its curve from `user/SignerConfig`, where `idemixgen --curve` wrote
it. Without a curve there, dlog uses FP256BN_AMCL and Aries uses BLS12_381_BBS.

FSC verifies the Idemix identity of a channel organization with that
organization's MSP in the channel configuration, built with idemix v0.4.0. The
MSP uses the curve the channel configuration names. The organization directory
given to configtxgen holds no `user/`, since a `user/SignerConfig` there would
put the user's secret key into the channel configuration, so the channel
configuration names no curve. The MSP then accepts dlog on FP256BN_AMCL and
Aries on BLS12-381 (BLS12_381_BBS or BLS12_381_BBS_GURVY). The Chaguar
committer v1.0.9 builds Idemix MSPs with the same idemix version. Fabric 3.1
orderers and peers build them for dlog on FP256BN_AMCL only, and reject a
channel configuration that holds an Aries Idemix MSP. On Chaguar, an Idemix MSP
generated with `idemixgen --aries --curve BLS12_381_BBS` avoids the AMCL
library that FP256BN_AMCL runs on.

### FSC node identity

The node identity, `fsc.identity.cert.file` and `fsc.identity.key.file` loaded
by the `file` key-management driver, is an ECDSA or an ML-DSA keypair. The
certificate file must hold a certificate that matches the key file; otherwise
the node fails at startup. The view deserializer and the signing identity of the
view client accept both schemes. The `pkcs11` driver, which keeps the key in an
HSM, supports ECDSA only. See
[Node configuration](configuration.md) for the keys.

The comm host decides whether an ML-DSA node identity can open sessions:

- The [WebSocket host](platform/view/services/comm/websocket.md) presents the
  `fsc.identity` keypair as its mutual-TLS certificate, over TLS 1.3 only. It
  derives peer IDs from ECDSA and ML-DSA keys and refuses any other key type.
  An ML-DSA node identity therefore works between FSC nodes over WebSocket.
- The [libp2p host](platform/view/services/comm/libp2p.md) supports ECDSA only.
  With an ML-DSA key, or any other key that is not ECDSA, the node fails at
  startup with an error that points to the WebSocket host.

### Fabric and Chaguar MSP identities

FSC loads, signs with and verifies ML-DSA MSP identities, in
`internal/fabric/msp` and `internal/fabric/identity/x509`.

- A channel MSP at version 3 accepts ML-DSA certificates. An MSP at an earlier
  version rejects them.
- The ECDSA low-S sanitizing of a certificate follows the algorithm that signed
  it. An ML-DSA leaf certificate issued by an ECDSA CA is sanitized; a
  certificate signed by an ML-DSA CA is not.
- FSC loads its own local MSP at MSP version 1.0, or at version 3 when one of
  its admin certificates is not ECDSA. Version 1.0 loads a folder with ML-DSA
  CAs and signers but rejects ML-DSA admin certificates; version 3 loads all
  three.

### PKCS#11 and HSMs

`fabric-lib-go` supports ML-DSA in its software BCCSP only. An ML-DSA signing
identity under a PKCS11 BCCSP fails at startup with an error that names the
cause. See [HSM support](configuration.md#hsm-support).

## Interoperability

Nodes on FSC releases before v0.31 reject ML-DSA identities. Upgrade every node
of a network before giving any node an ML-DSA identity; see
[Upgrading from v0.30 to v0.31](upgrade/v0.30-to-v0.31.md).

Fabric peers reject ML-DSA identities. A Chaguar network accepts them in
namespaces with an MSP rule, with committer 1.0.9 or later:

- The Chaguar membership of FSC and the committer validate ML-DSA MSP
  identities and verify their endorsements. Chaguar builds every channel MSP
  at version 3 or later, the version that accepts ML-DSA, so the channel needs
  no `V3_0` capability.
- `fxconfig` of the Chaguar tools v1.0.5 or later creates and updates
  namespaces with an ML-DSA MSP identity, over TLS with ML-DSA certificates.
- Namespaces with a threshold rule take no ML-DSA key. The committer verifies
  ML-DSA threshold endorsements, but `fxconfig` v1.0.5 creates threshold
  policies for ECDSA keys only.
- The committer serves and accepts ML-DSA TLS certificates over TLS 1.3, and so
  do FSC's connections to it.

ML-DSA also works end to end for FSC node identities between FSC nodes, with
sessions over the WebSocket host.

| Identity or component                    | ML-DSA                                   |
| ---------------------------------------- | ---------------------------------------- |
| FSC node identity (`fsc.identity`)       | yes                                      |
| View client signing identity             | yes                                      |
| WebSocket comm host                      | yes, over TLS 1.3                        |
| libp2p comm host                         | no, the node fails at startup            |
| FSC MSP identities, SW BCCSP             | yes, at channel MSP version 3            |
| FSC MSP identities, PKCS11 BCCSP         | no, the node fails at startup            |
| Fabric peers                             | no                                       |
| Chaguar, namespace with an MSP rule      | yes, with committer 1.0.9 or later       |
| Chaguar, namespace with a threshold rule | no, `fxconfig` takes ECDSA keys only     |
| Chaguar, TLS to the committer            | yes, over TLS 1.3                        |
| Idemix identities                        | no, pairing-based and not post-quantum   |
| FSC releases before v0.31                | no, they reject ML-DSA identities        |

## TLS

TLS uses the Go standard library (Go 1.27), not BCCSP. The key type of the
certificate picks the signature scheme of the handshake.

- ML-DSA TLS certificates work over TLS 1.3 only. gRPC listeners negotiate TLS
  1.2 to 1.3 by default. A gRPC listener with an ML-DSA certificate and a
  `maxVersion` below TLS 1.3 refuses to start. Dialled connections default to a
  TLS 1.3 ceiling.
- TLS keys are loaded from files by the standard library. They cannot live in an
  HSM through BCCSP.

### Key exchange

FSC sets no TLS `CurvePreferences`, so every TLS 1.3 connection FSC makes or
accepts offers the hybrid post-quantum key exchanges of Go: `X25519MLKEM768`,
`SecP256r1MLKEM768` and `SecP384r1MLKEM1024`. A connection uses one when the
other side supports it.

A connection that negotiates TLS 1.2 uses a classical key exchange. This happens
with a listener configured with `maxVersion: 771`, or with a peer that speaks
only TLS 1.2. The WebSocket host is TLS 1.3 only. Setting `GODEBUG=tlsmlkem=0`
disables the hybrid key exchanges.

## Test networks

The integration test harness `nwo` gives an FSC node an ML-DSA identity with
`fsc.WithPublicKeyAlgorithm` (`mldsa44`, `mldsa65` or `mldsa87`). For Fabric
and Chaguar MSP identities, the `PublicKeyAlgorithm` and `TLSPublicKeyAlgorithm`
fields of a topology organization set the signing and TLS keys of its CAs, peers
and users. Orderers stay ECDSA. See
[Choosing a node's identity key algorithm](dev/integration-tests/authoring.md#choosing-a-nodes-identity-key-algorithm).

## Out of scope

FSC does not support:

- ML-DSA keys held in an HSM.
- ML-DSA node identities on the libp2p host.
- Ed25519 signatures.
- Hybrid or composite signatures.
- TLS keys backed by BCCSP.
