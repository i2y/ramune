package ramune

import "testing"

func TestLookupServiceName(t *testing.T) {
	contents := `
# comment lines are ignored
ssh	22/tcp				# secure shell
ssh	22/udp
domain	53/udp
domain	53/tcp
badport not-a-port/tcp
noprot	80
   indented	8080/tcp
`
	if name, ok := lookupServiceName(contents, 22, "tcp"); !ok || name != "ssh" {
		t.Fatalf("port 22 = %q %v", name, ok)
	}
	if name, ok := lookupServiceName(contents, 53, "tcp"); !ok || name != "domain" {
		t.Fatalf("port 53 = %q %v", name, ok)
	}
	if name, ok := lookupServiceName(contents, 8080, "tcp"); !ok || name != "indented" {
		t.Fatalf("port 8080 = %q %v", name, ok)
	}
	for _, port := range []int{23, 80} {
		if name, ok := lookupServiceName(contents, port, "tcp"); ok {
			t.Errorf("port %d = %q", port, name)
		}
	}

	if name, ok := lookupServiceName("bootps 67/udp\n", 67, "tcp"); ok {
		t.Errorf("udp-only service as tcp = %q", name)
	}
	if name, ok := lookupServiceName("bootps 67/udp\nbootpc 68/tcp\n", 68, "tcp"); !ok || name != "bootpc" {
		t.Fatalf("tcp service = %q %v", name, ok)
	}
}
