package main

import (
	"path/filepath"
	"testing"
)

func TestSiteRenameRewritesRequestLogSiteName(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "rename.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	site, err := db.CreateSiteRecord(Site{Name: "Old Name", TargetURL: "https://media.example.com", ListenPort: 18081, IngressMode: ingressModePath, PathPrefix: "/old", PlaybackMode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateSiteRecord(Site{Name: "Other", TargetURL: "https://other.example.com", ListenPort: 18082, IngressMode: ingressModePath, PathPrefix: "/other", PlaybackMode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id   int64
		name string
	}{{site.ID, "Old Name"}, {other.ID, "Other"}} {
		if _, err := db.db.Exec(`INSERT INTO request_logs (site_id,site_name,resource_category,status_code,client_ip,user_agent,method,path,recorded_at_ms,timeline_at_ms) VALUES (?,?, 'api',200,'127.0.0.1','test','GET','/',1,1)`, row.id, row.name); err != nil {
			t.Fatal(err)
		}
	}
	site.Name = "New Name"
	if err := db.UpdateSiteRecord(*site); err != nil {
		t.Fatal(err)
	}
	var got, untouched string
	if err := db.db.QueryRow("SELECT site_name FROM request_logs WHERE site_id=?", site.ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "New Name" {
		t.Fatalf("log site_name = %q, want New Name", got)
	}
	if err := db.db.QueryRow("SELECT site_name FROM request_logs WHERE site_id=?", other.ID).Scan(&untouched); err != nil {
		t.Fatal(err)
	}
	if untouched != "Other" {
		t.Fatalf("other log site_name = %q, want Other", untouched)
	}
}
