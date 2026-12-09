/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tickets_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	nwoclient "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/client"
	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	viewclient "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/client"
)

// restClient calls one node's REST API the way an existing system would: over
// HTTPS, presenting a client certificate. nwo's clients present the node's own
// TLS certificate, which is the one the API trusts.
type restClient struct {
	*viewclient.HTTPClient
}

func newRESTClient(ii *integration.Infrastructure, node string) *restClient {
	cc := connection(ii, node)
	own := clientCert(ii, node)
	cc.TLS.Certificate, cc.TLS.Key = own.Certificate, own.Key
	c, err := viewclient.NewHTTPClient(cc)
	Expect(err).NotTo(HaveOccurred())
	return &restClient{HTTPClient: c}
}

// newNodeCertClient presents the node's own TLS certificate instead.
func newNodeCertClient(ii *integration.Infrastructure, node string) *restClient {
	c, err := viewclient.NewHTTPClient(connection(ii, node))
	Expect(err).NotTo(HaveOccurred())
	return &restClient{HTTPClient: c}
}

// clientCert returns the PEM client certificate and key of node's
// organization system (see issueClientCerts), as grpcconn.SecureOptions holds them.
func clientCert(ii *integration.Infrastructure, node string) grpcconn.SecureOptions {
	dir := ii.FscPlatform.NodeDir(replica(ii, node))
	cert, err := os.ReadFile(filepath.Join(dir, clientCertFile))
	Expect(err).NotTo(HaveOccurred())
	key, err := os.ReadFile(filepath.Join(dir, clientKeyFile))
	Expect(err).NotTo(HaveOccurred())
	return grpcconn.SecureOptions{Certificate: cert, Key: key}
}

// newCertlessClient trusts the node's server certificate but presents none of
// its own.
func newCertlessClient(ii *integration.Infrastructure, node string) *restClient {
	cc := connection(ii, node)
	cc.TLS.RequireClientCert = false
	c, err := viewclient.NewHTTPClient(cc)
	Expect(err).NotTo(HaveOccurred())
	return &restClient{HTTPClient: c}
}

func connection(ii *integration.Infrastructure, node string) *grpcconn.ConnectionConfig {
	cc, err := nwoclient.NewWebConnectionConfigFromFSC(ii.FscPlatform.NodeDir(replica(ii, node)))
	Expect(err).NotTo(HaveOccurred())
	return cc
}

func replica(ii *integration.Infrastructure, node string) *nwonode.Replica {
	for _, r := range ii.FscPlatform.Peers {
		if r.Name == node {
			return r
		}
	}
	Fail("no FSC node named " + node)
	return nil
}

// do sends a request with an optional JSON body and returns the status and the
// raw response body.
func (c *restClient) do(method, path string, body any) (int, []byte) {
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.URL+path, in)
	Expect(err).NotTo(HaveOccurred())
	resp, err := c.Do(req)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, out
}

// errorCode returns the "error" field of an error body.
func errorCode(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	Expect(json.Unmarshal(body, &e)).To(Succeed(), string(body))
	return e.Error
}
