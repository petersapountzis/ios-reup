package signing

import (
	"testing"
	"time"
)

func sample(now time.Time) Profile {
	return Profile{TeamIdentifier: []string{"TEAM"}, DeveloperCertificates: [][]byte{{12}}, ProvisionedDevices: []string{"phone"}, Entitlements: map[string]any{"application-identifier": "TEAM.example.app", "get-task-allow": true}, ExpirationDate: now.Add(time.Hour)}
}

func TestRenewal(t *testing.T) {
	now := time.Now()
	old := sample(now)
	if Compatible(old, old, "phone", now) {
		t.Fatal("unchanged expiry accepted")
	}
	p := sample(now)
	p.ExpirationDate = now.Add(7 * 24 * time.Hour)
	if !Compatible(old, p, "phone", now) {
		t.Fatal("valid profile rejected")
	}
	if Compatible(old, p, "other", now) || Compatible(old, p, "phone", p.ExpirationDate) {
		t.Fatal("wrong device or expired")
	}
	p.DeveloperCertificates = [][]byte{{99}}
	if Compatible(old, p, "phone", now) {
		t.Fatal("certificate drift")
	}
	p.DeveloperCertificates = old.DeveloperCertificates
	p.Entitlements["extra"] = true
	if Compatible(old, p, "phone", now) {
		t.Fatal("entitlement drift")
	}
}

func TestProfileScope(t *testing.T) {
	p := sample(time.Now())
	if !p.Matches("TEAM", "example.app", "phone") || p.Matches("OTHER", "example.app", "phone") || p.Matches("TEAM", "example.app.ext", "phone") || p.Matches("TEAM", "example.app", "other") {
		t.Fatal("wrong profile scope")
	}
}
