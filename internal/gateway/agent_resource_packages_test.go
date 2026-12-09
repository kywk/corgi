package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func testAgentResourcePackageSettings(body []byte) AgentResourceSettings {
	settings := agentResourceTestSettings("Published Skill instructions.\n")
	settings.RequiredTools = []string{}
	settings.Package = &agentresources.Package{
		HostType: "codex", Version: "1.0.0", Entrypoint: "SKILL.md",
		Attachments: []agentresources.Attachment{{Path: "SKILL.md", SizeBytes: len(body), SHA256: agentresources.Digest(body)}},
	}
	setTestAgentResourcePackageDigest(&settings)
	return settings
}

func setTestAgentResourcePackageDigest(s *AgentResourceSettings) {
	s.Package.SHA256 = agentResourcePackageHash(*s.Package, agentresources.Digest([]byte(s.TextBody)), s.RequiredTools)
}

func TestAgentResourcePackageDigestAndDecode(t *testing.T) {
	s := testAgentResourcePackageSettings([]byte("# QA format\n"))
	s.TextBody = "依宿主安裝的 QA 流程執行。\n"
	s.RequiredTools = []string{"notes.read"}
	setTestAgentResourcePackageDigest(&s)
	if s.Package.SHA256 != "c8a335948bf2cc16d5c82923619fa39e7b282b7106cd93e316a9eadc529775a7" {
		t.Fatalf("package digest differs from the contract fixture: %s", s.Package.SHA256)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var input agentResourceInputSettings
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if _, err := input.validated("skill"); err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	reordered, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var retry agentResourceInputSettings
	if err := json.Unmarshal(reordered, &retry); err != nil || !bytes.Equal(jsonHash(input), jsonHash(retry)) {
		t.Fatal("reordering JSON properties changed the decoded idempotency input")
	}
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"explicit null", []byte(`{"package":null}`)},
		{"extra setting", []byte(`{"unknown":false}`)},
		{"extra package field", []byte(`{"package":{"unknown":false}}`)},
		{"null asset ID", bytes.Replace(raw, []byte(`"path":"SKILL.md"`), []byte(`"path":"SKILL.md","asset_id":null`), 1)},
		{"empty asset ID", bytes.Replace(raw, []byte(`"path":"SKILL.md"`), []byte(`"path":"SKILL.md","asset_id":""`), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal(tc.raw, new(agentResourceInputSettings)); err == nil {
				t.Fatal("invalid package settings were accepted")
			}
		})
	}
}

func TestAgentResourcePackageValidation(t *testing.T) {
	const prefix = "/settings/package"
	for _, tc := range []struct {
		name  string
		field string
		edit  func(*agentresources.Package)
	}{
		{"host", "/host_type", func(p *agentresources.Package) { p.HostType = "bad host" }},
		{"version", "/version", func(p *agentresources.Package) { p.Version = ".1" }},
		{"empty list", "/attachments", func(p *agentresources.Package) { p.Attachments = nil }},
		{"too many", "/attachments", func(p *agentresources.Package) { p.Attachments = make([]agentresources.Attachment, 17) }},
		{"entrypoint case", "/entrypoint", func(p *agentresources.Package) { p.Entrypoint = "skill.md" }},
		{"zero bytes", "/attachments/0/size_bytes", func(p *agentresources.Package) { p.Attachments[0].SizeBytes = 0 }},
		{"uppercase digest", "/attachments/0/sha256", func(p *agentresources.Package) { p.Attachments[0].SHA256 = strings.Repeat("A", 64) }},
		{"same digest different length", "/attachments/1/size_bytes", func(p *agentresources.Package) {
			a := p.Attachments[0]
			a.Path = "another.md"
			a.SizeBytes++
			p.Attachments = append(p.Attachments, a)
		}},
		{"canonical digest", "/sha256", func(p *agentresources.Package) { p.Version = "2" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testAgentResourcePackageSettings([]byte("package bytes"))
			tc.edit(s.Package)
			var err *agentResourceError
			if got := s.validate("skill"); !errors.As(got, &err) || err.status != 400 || err.Field != prefix+tc.field {
				t.Fatalf("validation = %#v, want invalid_request at %s", got, prefix+tc.field)
			}
		})
	}
	for _, path := range []string{"", "/main.sh", "main.sh/", "a//b", "../main.sh", "dir/./main.sh", `dir\main.sh`, "dir/本文.md", strings.Repeat("x", 129), strings.Repeat("x", 128) + "/" + strings.Repeat("x", 127)} {
		if validAgentResourcePackagePath(path) {
			t.Errorf("invalid package path accepted: %q", path)
		}
	}
	for _, paths := range [][2]string{{"skill.md", "SKILL.md"}, {"Dir", "DIR/file"}, {"dir/file", "dir"}} {
		s := testAgentResourcePackageSettings([]byte("package bytes"))
		s.Package.Entrypoint, s.Package.Attachments[0].Path = paths[0], paths[0]
		a := s.Package.Attachments[0]
		a.Path = paths[1]
		s.Package.Attachments = append(s.Package.Attachments, a)
		setTestAgentResourcePackageDigest(&s)
		var err *agentResourceError
		if got := s.validate("skill"); !errors.As(got, &err) || err.Field != prefix+"/attachments/1/path" {
			t.Fatalf("collision for %v produced %#v", paths, got)
		}
	}
	s := testAgentResourcePackageSettings([]byte("package bytes"))
	if err := s.validate("harness"); err == nil {
		t.Fatal("a Harness accepted a package")
	}
}

func TestAgentResourceAttachmentLimits(t *testing.T) {
	s := testAgentResourcePackageSettings([]byte("package bytes"))
	s.Package.Attachments[0].SizeBytes = agentresources.MaxAssetBytes + 1
	assertAgentResourceAttachmentLimit(t, s.validate("skill"), "/settings/package/attachments/0/size_bytes",
		agentresources.MaxAssetBytes, agentresources.MaxAssetBytes+1)
	first := s.Package.Attachments[0]
	first.SizeBytes = agentresources.MaxAssetBytes
	s.Package.Attachments = []agentresources.Attachment{first}
	for i := 1; i < 4; i++ {
		attachment := first
		attachment.Path = fmt.Sprintf("dir_%d/SKILL.md", i)
		s.Package.Attachments = append(s.Package.Attachments, attachment)
	}
	setTestAgentResourcePackageDigest(&s)
	if err := s.validate("skill"); err != nil {
		t.Fatal(err)
	}
	oneByte := agentresources.Attachment{Path: "extra", SizeBytes: 1, SHA256: agentresources.Digest([]byte("a"))}
	overLimit := *s.Package
	overLimit.Attachments = append(overLimit.Attachments, oneByte)
	assertAgentResourceAttachmentLimit(t, validateAgentResourcePackage("skill", &overLimit, "", nil),
		"/settings/package/attachments/4/size_bytes", agentresources.MaxPackageBytes, agentresources.MaxPackageBytes+1)
	m := agentresources.Manifest{Entries: []agentresources.Entry{{Package: s.Package}, {Package: s.Package}}}
	if err := populateAgentResourcePackageMetadata(&m); err != nil || m.AttachmentsSizeBytes != agentresources.MaxResolveAssetsBytes {
		t.Fatalf("exact manifest byte limit: %d, %v", m.AttachmentsSizeBytes, err)
	}
	m.Entries = append(m.Entries, agentresources.Entry{Package: &agentresources.Package{Attachments: []agentresources.Attachment{oneByte}}})
	assertAgentResourceAttachmentLimit(t, populateAgentResourcePackageMetadata(&m), "/entries/2/package/attachments/0/size_bytes",
		agentresources.MaxResolveAssetsBytes, agentresources.MaxResolveAssetsBytes+1)
	package16 := &agentresources.Package{Attachments: make([]agentresources.Attachment, 16)}
	for i := range package16.Attachments {
		package16.Attachments[i] = oneByte
	}
	m.Entries = []agentresources.Entry{{Package: package16}, {Package: package16}, {Package: package16}, {Package: package16}}
	if err := populateAgentResourcePackageMetadata(&m); err != nil || m.AttachmentsSizeBytes != 64 {
		t.Fatalf("exact manifest count limit: %d, %v", m.AttachmentsSizeBytes, err)
	}
	m.Entries = append(m.Entries, agentresources.Entry{Package: package16})
	var err *agentResourceError
	if got := populateAgentResourcePackageMetadata(&m); !errors.As(got, &err) || err.status != 400 || err.Field != "/entries/4/package/attachments/0" {
		t.Fatalf("manifest count limit = %#v", got)
	}
}

func assertAgentResourceAttachmentLimit(t *testing.T, got error, field string, limit, actual int) {
	t.Helper()
	var err *agentResourceError
	if !errors.As(got, &err) || err.Code != "resource_content_too_large" || err.status != 413 || err.Field != field ||
		err.LimitBytes != limit || err.ActualBytes == nil || *err.ActualBytes != actual {
		t.Fatalf("size limit = %#v, want %s with %d and %d bytes", got, field, limit, actual)
	}
}

func TestAgentResourceBinaryTransport(t *testing.T) {
	mux := http.NewServeMux()
	g := &Gateway{mux: mux}
	path := "/v1/admin/agent-resources/skill/draft/attachments/digest"
	var upload agentResourceUpload
	mux.HandleFunc("PUT /v1/admin/agent-resources/{resource_id}/draft/attachments/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		upload, ok = r.Context().Value(agentResourceUploadKey{}).(agentResourceUpload)
		if !ok {
			t.Fatal("binary body was not buffered before dispatch")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	data := bytes.Repeat([]byte{0xfa}, agentresources.MaxAssetBytes+2)
	reader := bytes.NewReader(data[:agentresources.MaxAssetBytes])
	r := httptest.NewRequest(http.MethodPut, path, reader)
	r.Header.Set("Content-Type", agentResourceBinaryType)
	r.Header.Set("Content-Encoding", "identity")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 204 || r.Pattern == "" || upload.err != nil || !bytes.Equal(upload.data, data[:agentresources.MaxAssetBytes]) ||
		upload.sha256 != agentresources.Digest(upload.data) {
		t.Fatalf("binary upload at the limit = %d, %d bytes, %v", w.Code, len(upload.data), upload.err)
	}
	reader.Reset(data)
	r = httptest.NewRequest(http.MethodPut, path, reader)
	r.Header.Set("Content-Type", agentResourceBinaryType)
	g.ServeHTTP(httptest.NewRecorder(), r)
	assertAgentResourceAttachmentLimit(t, upload.err, "/body", agentresources.MaxAssetBytes, len(data))
	if reader.Len() != len(data) {
		t.Fatal("oversized Content-Length was accepted for network reading")
	}
	r = httptest.NewRequest(http.MethodPut, path, reader)
	r.ContentLength = -1
	r.Header.Set("Content-Type", agentResourceBinaryType)
	g.ServeHTTP(httptest.NewRecorder(), r)
	var tooLarge *agentResourceError
	if !errors.As(upload.err, &tooLarge) || tooLarge.status != 413 || tooLarge.ActualBytes != nil || reader.Len() != 1 {
		t.Fatalf("chunked overflow = %#v with %d unread bytes", upload.err, reader.Len())
	}
	if len(upload.data) != 0 {
		t.Fatal("oversized bytes were passed to the upload handler")
	}
	w = httptest.NewRecorder()
	asset := data[:3]
	writeReply(w, respond(http.StatusOK, agentResourceAssetReply(asset)))
	if !bytes.Equal(w.Body.Bytes(), asset) || w.Header().Get("Content-Type") != agentResourceBinaryType ||
		w.Header().Get("Content-Length") != strconv.Itoa(len(asset)) || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected binary response: %+v", w.Result())
	}
	w = httptest.NewRecorder()
	writeReply(w, respond(http.StatusOK, []byte("text")))
	if w.Header().Get("Content-Type") != "application/json" || w.Body.String() != "\"dGV4dA==\"\n" {
		t.Fatal("the typed binary reply changed ordinary JSON response encoding")
	}
}

func TestAgentResourcePackageCapabilityValidation(t *testing.T) {
	var c agentresources.Capabilities
	if err := decodeAgentResourcePackageCapabilities(&c, json.RawMessage(`[]`), json.RawMessage(`[]`)); err != nil {
		t.Fatal(err)
	}
	if err := decodeAgentResourcePackageCapabilities(&c, nil, json.RawMessage(`null`)); err == nil {
		t.Fatal("null ready_packages was accepted")
	}
	if err := decodeAgentResourcePackageCapabilities(&c, json.RawMessage(`null`), nil); err == nil {
		t.Fatal("null package_hosts was accepted")
	}
	if err := decodeAgentResourcePackageCapabilities(&c, nil, json.RawMessage(`[ {"ref":{"unexpected":true}} ]`)); err == nil {
		t.Fatal("an unknown ready package field was accepted")
	}
	ready := agentresources.ReadyPackage{WorkspaceID: "qa", ProjectID: "other", PackageRequirement: agentresources.PackageRequirement{
		Ref: agentresources.Ref{ResourceID: "skill", Revision: 1}, HostType: "codex", PackageSHA256: strings.Repeat("a", 64),
	}}
	node := Node{Projects: []NodeProject{{"ws", "local"}}}
	op := &operation{}
	c = agentresources.Capabilities{PackageHosts: []string{"codex"}, ReadyPackages: []agentresources.ReadyPackage{ready}}
	if err := op.validateAgentResourcePackageCapabilities(node, &c); err != errNotFound {
		t.Fatalf("ready package from an unenrolled Project returned %v", err)
	}
	c.ReadyPackages = append(c.ReadyPackages, ready)
	var err *apiError
	if got := op.validateAgentResourcePackageCapabilities(node, &c); !errors.As(got, &err) || err.status != 400 {
		t.Fatalf("duplicate package returned %v", got)
	}
}
