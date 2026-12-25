package scan

import "testing"

func TestPypiLock(t *testing.T) {
	got, err := pypiLock([]byte(`{"requires_dist":["requests>=2.19,<3","urllib3 (<2,>=1.24.1)","Django[argon2]~=3.2","numpy","jinja2==2.10.*",
		"pytest>=7; extra == 'test'","tomli>=1.1.0; python_version < '3.11'","x @ https://example.com/x.whl","old<2"]}`))
	want := "requests==2.19\nurllib3==1.24.1\nDjango==3.2\njinja2==2.10\ntomli==1.1.0\n"
	if err != nil || string(got) != want {
		t.Errorf("got %q, %v\nwant %q", got, err, want)
	}
}

func TestCargoLock(t *testing.T) {
	got, err := cargoLock([]byte(`{"deps":[{"name":"serde","req":"^1.0.100","kind":"normal"},{"name":"dice","package":"rand","req":">=0.8, <0.9","kind":"normal"},
		{"name":"any","req":"*","kind":"normal"},{"name":"criterion","req":"^0.5","kind":"dev"},{"name":"cc","req":"=1.0.3","kind":"build"}]}`))
	want := "version = 3\n\n[[package]]\nname = \"serde\"\nversion = \"1.0.100\"\n\n[[package]]\nname = \"rand\"\nversion = \"0.8.0\"\n\n[[package]]\nname = \"cc\"\nversion = \"1.0.3\"\n"
	if err != nil || string(got) != want {
		t.Errorf("got %q, %v\nwant %q", got, err, want)
	}
}
