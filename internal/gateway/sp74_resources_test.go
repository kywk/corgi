package gateway

import (
	"reflect"
	"testing"
	"time"

	ar "github.com/whippet/corgi/internal/agentresources"
)

func TestSP74SkillEvidence(t *testing.T) {
	s := testAgentResourcePackageSettings([]byte("# Summary"))
	s.Package.Attachments = append(s.Package.Attachments, ar.Attachment{Path: "notes/template.md", SizeBytes: 3, SHA256: textSHA256("abc")})
	setTestAgentResourcePackageDigest(&s)
	entry := resourceTextEntry("skill", "platform_resource", "platform", s.TextBody, s.RequiredTools)
	entry.Ref = &ar.Ref{ResourceID: "approved", Revision: 2}
	entry.Package = s.Package
	m := &ar.Manifest{ManifestVersion: 2, ResolverVersion: 2, AgentRevision: 1, AssignmentRevision: 1, ResolvedTextSizeBytes: entry.TextSizeBytes, Entries: []ar.Entry{entry}}
	if err := populateAgentResourcePackageMetadata(m); err != nil {
		t.Fatal(err)
	}
	m.ManifestSHA256 = m.Hash()
	p := &ar.PolicySnapshot{PolicyFormatVersion: 2, Resolution: ar.PolicyResolution{
		ManifestVersion: 2, ResolverVersion: 2, AgentRevision: 1, AssignmentRevision: 1, ResolvedTextSizeBytes: m.ResolvedTextSizeBytes, AttachmentsSizeBytes: m.AttachmentsSizeBytes,
		RequiredHostCapabilities: []string{ar.LayeredLoad}, ResultMode: ar.HostReference,
		InstructionLayers: []ar.InstructionLayer{{Layer: ar.PlatformRequired}, {Layer: ar.StandardInstructions, Entries: []ar.PolicyEntry{{Entry: m.Metadata().Entries[0], Name: s.Name}}}},
	}}
	var err error
	p.PolicySnapshotDigest, err = p.Hash()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := p.WorkerManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	l := childLoad{attempt: "attempt", claimed: now, until: now.Add(time.Minute), manifest: wire.ManifestSHA256, policy: p.PolicySnapshotDigest,
		snapshot: CompanyAgentSnapshot{Resources: m, ResourcePolicy: p},
		event:    ar.LoadReceipt{AttemptID: "attempt", ReportedAt: now, LoadEvent: ar.LoadEvent{EventID: "loaded", Status: "loaded", ManifestSHA256: wire.ManifestSHA256, PolicySnapshotDigest: p.PolicySnapshotDigest}}}
	pin := childSkill{Ref: *entry.Ref, name: "platform.summary", textDigest: entry.TextSHA256, packageDigest: s.Package.SHA256, assets: []string{textSHA256("# Summary"), textSHA256("abc")}}
	got, err := l.resources([]childSkill{pin})
	want := crObject{"skills": []crObject{{"name": pin.name, "version": "1.0.0", "manifestSha256": wire.ManifestSHA256, "loaded": true, "files": []crObject{
		{"path": "SKILL.md", "sha256": pin.assets[0]}, {"path": "notes/template.md", "sha256": pin.assets[1]},
	}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("wrong projection: %v %v", got, err)
	}
	if got, err = l.resources(nil); err != nil || !reflect.DeepEqual(got, crObject{"skills": []crObject{}}) {
		t.Fatal("exposed an unapproved skill")
	}
	reject := func(load childLoad, s childSkill, want error) {
		t.Helper()
		if got, err := load.resources([]childSkill{s}); got != nil || err != want {
			t.Fatalf("got %v %v, want %v", got, err, want)
		}
	}
	bad := l
	bad.event.AttemptID = "other"
	reject(bad, pin, errChildLoadUnverified)
	bad = l
	bad.event.ReportedAt = now.Add(2 * time.Minute)
	reject(bad, pin, errChildLoadUnverified)
	bad = l
	bad.event.ManifestSHA256 = textSHA256("other")
	reject(bad, pin, errResourceLoadDigestMismatch)
	missing := pin
	missing.assets = nil
	reject(l, missing, errChildLoadUnverified)
	missing = pin
	missing.assets = []string{pin.assets[1], pin.assets[0]}
	reject(l, missing, errResourceLoadDigestMismatch)
	entry.Package.Attachments[1].Path = "../invalid"
	reject(l, pin, errResourceLoadDigestMismatch)
}
