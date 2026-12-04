/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package topology

const DefaultConfigTxTemplate = `---
{{ with $w := . -}}
Organizations:{{ range .PeerOrgs }}
- &{{ .MSPID }}
  Name: {{ .Name }}
  ID: {{ .MSPID }}
  MSPDir: {{ $w.PeerOrgMSPDir . }}
  Policies:
    {{- if .EnableNodeOUs }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.peer', '{{.MSPID}}.client')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.client')
    Endorsement:
      Type: Signature
      Rule: OR('{{.MSPID}}.peer')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
    {{- else }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Endorsement:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
    {{- end }}
  {{- $anchors := $w.AnchorsInOrg .Name }}
  {{- if $anchors }}
  AnchorPeers:{{ range $anchors }}
  - Host: {{ $w.PeerHost . }}
    Port: {{ $w.PeerPort . "Listen" }}
  {{- end }}
  {{- end }}
{{- end }}
{{- range .IdemixOrgs }}
- &{{ .MSPID }}
  Name: {{ .Name }}
  ID: {{ .MSPID }}
  MSPDir: {{ $w.IdemixOrgMSPDir . }}
  MSPType: idemix
  Policies:
    {{- if .EnableNodeOUs }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.peer', '{{.MSPID}}.client')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.client')
    Endorsement:
      Type: Signature
      Rule: OR('{{.MSPID}}.peer')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
    {{- else }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Endorsement:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
    {{- end }}
{{ end }}
{{- range .OrdererOrgs }}
- &{{ .MSPID }}
  Name: {{ .Name }}
  ID: {{ .MSPID }}
  MSPDir: {{ $w.OrdererOrgMSPDir . }}
  Policies:
  {{- if .EnableNodeOUs }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.orderer', '{{.MSPID}}.client')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin', '{{.MSPID}}.orderer', '{{.MSPID}}.client')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
  {{- else }}
    Readers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Writers:
      Type: Signature
      Rule: OR('{{.MSPID}}.member')
    Admins:
      Type: Signature
      Rule: OR('{{.MSPID}}.admin')
  {{- end }}
  OrdererEndpoints:{{ range $w.OrderersInOrg .Name }}
  {{- if $w.Consensus.ArmaSharedConfig }}
  {{- /* An Arma party is reached at two addresses: a client broadcasts to its router
         and pulls blocks from its assembler. The ports match the shared configuration,
         which is why the consenter is not on the Listen port the router takes. */}}
  - id={{ .Id }},broadcast,{{ $w.OrdererAddress . "Listen" }}
  - id={{ .Id }},deliver,{{ $w.OrdererAddress . "ArmaAssembler" }}
  {{- else if eq $w.Consensus.Type "arma" }}
  - {{ $w.OrdererAddress (index $.Orderers 0) "Listen" }}
  {{- else }}
  - {{ $w.OrdererAddress . "Listen" }}
  {{- end }}
  {{- end }}
{{ end }}

Channel: &ChannelDefaults
  Capabilities:
    V2_0: true
  Policies: &DefaultPolicies
    Readers:
      Type: ImplicitMeta
      Rule: ANY Readers
    Writers:
      Type: ImplicitMeta
      Rule: ANY Writers
    Admins:
      Type: ImplicitMeta
      Rule: MAJORITY Admins

Profiles:{{ range .Profiles }}
  {{ .Name }}:
    {{- if .ChannelCapabilities}}
    Capabilities:{{ range .ChannelCapabilities}}
      {{ . }}: true
    {{- end}}
    Policies:
      <<: *DefaultPolicies
    {{- else }}
    <<: *ChannelDefaults
    {{- end}}
    {{- if .Orderers }}
    Orderer:
      OrdererType: {{ $w.Consensus.Type }}
      {{- if .Blocks}}
      BatchTimeout: {{ .Blocks.BatchTimeout }}s
      BatchSize:
        MaxMessageCount: {{ .Blocks.MaxMessageCount }}
        AbsoluteMaxBytes: {{ .Blocks.AbsoluteMaxBytes }} MB
        PreferredMaxBytes: {{ .Blocks.PreferredMaxBytes }} KB
      {{- else }}
      BatchTimeout: 1s
      BatchSize:
        MaxMessageCount: 500
        AbsoluteMaxBytes: 98 MB
        PreferredMaxBytes: 2048 KB
      {{- end}}
      Capabilities:
        V2_0: true
      {{- if eq $w.Consensus.Type "BFT" }}
      {{- if .SmartBFT}}
      SmartBFT:
        RequestBatchMaxCount:      100
        RequestBatchMaxBytes:      10485760
        RequestBatchMaxInterval:   50ms
        IncomingMessageBufferSize: 200
        RequestPoolSize:           400
        RequestForwardTimeout:     2s
        RequestComplainTimeout:    20s
        RequestAutoRemoveTimeout:  3m
        ViewChangeResendInterval:  5s
        ViewChangeTimeout:         20s
        LeaderHeartbeatTimeout:    {{ .SmartBFT.LeaderHeartbeatTimeout }}s
        LeaderHeartbeatCount:      {{ .SmartBFT.LeaderHeartbeatCount }}
        CollectTimeout:            1s
        SyncOnStart:               false
        SpeedUpViewChange:         false
      {{- end }}
      {{- end }}
      {{- if eq $w.Consensus.Type "etcdraft" }}
      EtcdRaft:
        Options:
          TickInterval: 500ms
          SnapshotIntervalSize: 1 KB
        Consenters:{{ range .Orderers }}{{ with $w.Orderer . }}
        - Host: 127.0.0.1
          Port: {{ $w.OrdererPort . "Cluster" }}
          ClientTLSCert: {{ $w.OrdererLocalCryptoDir . "tls" }}/server.crt
          ServerTLSCert: {{ $w.OrdererLocalCryptoDir . "tls" }}/server.crt
        {{- end }}{{- end }}
      {{- end }}
      {{- if or (eq $w.Consensus.Type "BFT") (eq $w.Consensus.Type "arma") }}
      ConsenterMapping:{{ range .Orderers }}{{ with $w.Orderer . }}
      {{- $arma := eq $w.Consensus.Type "arma" }}
      {{- $endpoint := . }}
      {{- /* An arma network that orders through the fabric-x committer container has a
             single ordering endpoint, the one the container binds, so every logical
             consenter shares the address and TLS material of the network's first
             orderer while keeping its own id and signing identity.

             An Arma orderer is different: each party runs its own consenter, and every
             node validates the bootstrap block against the shared configuration at
             startup, which requires each ConsenterMapping entry to match its own
             party's consenter. Those networks therefore keep one endpoint per orderer.
             ArmaSharedConfig tells them apart, as only an Arma network has one. */}}
      {{- if and $arma (not $w.Consensus.ArmaSharedConfig) }}{{ $endpoint = index $.Orderers 0 }}{{ end }}
      - ID: {{ .Id }}
        Host: {{ $w.OrdererHost $endpoint }}
        Port: {{ if and $arma (not $w.Consensus.ArmaSharedConfig) }}{{ $w.OrdererPort $endpoint "Listen" }}{{ else }}{{ $w.OrdererPort $endpoint "Cluster" }}{{ end }}
        MSPID: {{ ($w.Organization .Organization).MSPID }}
        ClientTLSCert: {{ $w.OrdererLocalCryptoDir $endpoint "tls" }}/server.crt
        ServerTLSCert: {{ $w.OrdererLocalCryptoDir $endpoint "tls" }}/server.crt
        Identity: {{ $w.OrdererSignCert . }}
        {{- end }}{{- end }}
      {{- end }}
      {{- with $w.Consensus.ArmaSharedConfig }}
      Arma:
        Path: {{ . }}
      {{- end }}
      Organizations:{{ range $w.OrgsForOrderers .Orderers }}
      - *{{ .MSPID }}
      {{- end }}
      Policies:
        Readers:
          Type: ImplicitMeta
          Rule: ANY Readers
        Writers:
          Type: ImplicitMeta
          Rule: ANY Writers
        Admins:
          Type: ImplicitMeta
          Rule: MAJORITY Admins
        BlockValidation:
          Type: ImplicitMeta
          Rule: ANY Writers
    {{- end }}
    Application:
      Capabilities:
      {{- if .AppCapabilities }}{{ range .AppCapabilities }}
        {{ . }}: true
        {{- end }}
      {{- else }}
        V1_3: true
      {{- end }}
      Organizations:{{ range .Organizations }}
      - *{{ ($w.Organization .).MSPID }}
      {{- end}}
      Policies:
      {{- if .Policies }}{{ range .Policies }} 
        {{ .Name }}:
          Type: {{ .Type }}
          Rule: {{ .Rule }}
      {{- end }}
      {{- else }}
        Readers:
          Type: ImplicitMeta
          Rule: ANY Readers
        Writers:
          Type: ImplicitMeta
          Rule: ANY Writers
        Admins:
          Type: ImplicitMeta
          Rule: MAJORITY Admins
        LifecycleEndorsement:
          Type: ImplicitMeta
          Rule: "MAJORITY Endorsement"
        Endorsement:
          Type: ImplicitMeta
          Rule: "MAJORITY Endorsement"
    {{- end }}
    Consortium: {{ .Consortium }}
{{- end }}
{{ end }}
`
