package objectstore

import (
	"strings"
	"testing"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestPhysicalKeyContract(t *testing.T) {
	s := xp.Scope{OrganizationID: "Org", ProjectID: "p:1", EnvironmentID: "dev"}
	k := Key{Family: "artifacts", Digest: Digest([]byte("synthetic"))}
	key, err := ObjectKey(s, k)
	if err != nil || key != "v1/org/4f7267/project/703a31/environment/646576/artifacts/"+strings.TrimPrefix(k.Digest, "sha256:") {
		t.Fatal(key, err)
	}
	for _, foreign := range []xp.Scope{{OrganizationID: "org", ProjectID: "p:1", EnvironmentID: "dev"}, {OrganizationID: "Org", ProjectID: "p:2", EnvironmentID: "dev"}, {OrganizationID: "Org", ProjectID: "p:1", EnvironmentID: "prod"}} {
		other, _ := ObjectKey(foreign, k)
		if other == key {
			t.Fatal("tenant key collision")
		}
	}
	for _, k := range []Key{{Family: "../artifacts", Digest: k.Digest}, {Family: "artifacts", Digest: "sha256:" + strings.Repeat("A", 64)}, {Family: "artifacts", Digest: k.Digest + "/"}} {
		if _, err := ObjectKey(s, k); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	s.OrganizationID = "../org"
	if _, err := ObjectKey(s, k); err == nil {
		t.Fatal("scope traversal accepted")
	}
}
