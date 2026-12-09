/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

// DefaultTemplate is the main of a node: it installs the node's SDKs and registers its
// factories and responders in the setup function of cli.Execute. It imports FSC packages
// below {{ FSC }}, the module path of the FSC root module the node is built against. It
// gets the view registry through Node.GetService, so that it builds at every release
// with node/cli, whatever the signature of view.GetRegistry there. It builds the node with
// node.New, or with NewFromConfPath where LegacyNode is true, at a release before v0.32.
// ponytail: drop LegacyNode once FSC_OLDER_RELEASE and FSC_PREVIOUS_RELEASE are v0.32 or later.
const DefaultTemplate = `/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	{{ if InstallView }}"reflect"

	{{ end }}fscnode "{{ FSC }}/node"
	fsccli "{{ FSC }}/node/cli"

	{{ if InstallView }}viewregistry "{{ FSC }}/platform/view/services/viewservice"{{ end }}
	{{- range .Imports }}
	{{ Alias . }} "{{ . }}"{{ end }}
)

func main() {
	{{- if LegacyNode }}
	n := fscnode.NewFromConfPath("")
	{{- else }}
	n, err := fscnode.New("")
	if err != nil {
		panic(err)
	}
	{{- end }}
	{{- range .SDKs }}
	n.InstallSDK({{ .Type }})
	{{ end }}
	fsccli.Execute(n, func() error {
		{{- if InstallView }}
		s, err := n.GetService(reflect.TypeFor[*viewregistry.Registry]())
		if err != nil {
			return err
		}
		registry := s.(*viewregistry.Registry)
		{{- range .Factories }}
		if err := registry.RegisterFactory("{{ .Id }}", {{ .Type }}); err != nil {
			return err
		}{{ end }}
		{{- range .Responders }}
		if err := registry.{{ if .ProtocolName }}RegisterResponderWithOptions({{ .Responder }}, {{ .Initiator }}, viewregistry.WithProtocol({{ printf "%q" .ProtocolComponent }}, {{ printf "%q" .ProtocolName }})){{ else }}RegisterResponder({{ .Responder }}, {{ .Initiator }}){{ end }}; err != nil {
			return err
		}{{ end }}
		{{ end }}
		return nil
	})
}
`

// TemplateWithoutCLI is the main of DefaultTemplate for an FSC release without the node/cli
// package, v0.29 and older; the mixed-version suites build it at such a release.
// ponytail: delete once FSC_OLDER_RELEASE and FSC_PREVIOUS_RELEASE both have node/cli.
const TemplateWithoutCLI = `/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	fscnode "{{ FSC }}/node"

	{{ if InstallView }}viewregistry "{{ FSC }}/platform/view/services/viewservice"{{ end }}
	{{- range .Imports }}
	{{ Alias . }} "{{ . }}"{{ end }}
)

func main() {
	n := fscnode.New()
	{{- range .SDKs }}
	n.InstallSDK({{ .Type }})
	{{ end }}
	n.Execute(func() error {
		{{- if InstallView }}
		registry := viewregistry.GetRegistry(n)
		{{- range .Factories }}
		if err := registry.RegisterFactory("{{ .Id }}", {{ .Type }}); err != nil {
			return err
		}{{ end }}
		{{- range .Responders }}
		registry.{{ if .ProtocolName }}RegisterResponderWithOptions({{ .Responder }}, {{ .Initiator }}, viewregistry.WithProtocol({{ printf "%q" .ProtocolComponent }}, {{ printf "%q" .ProtocolName }})){{ else }}RegisterResponder({{ .Responder }}, {{ .Initiator }}){{ end }}{{ end }}
		{{ end }}
		return nil
	})
}
`
