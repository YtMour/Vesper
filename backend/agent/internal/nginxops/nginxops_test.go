package nginxops

import "testing"

func TestParseNginxVhosts(t *testing.T) {
	text := `user www-data;
worker_processes auto;

http {
    include /etc/nginx/mime.types;
    sendfile on;

    server {
        listen 80;
        listen [::]:80;
        server_name example.com www.example.com;
        root /var/www/html;

        location / {
            try_files $uri $uri/ =404;
        }
    }

    server {
        listen 443 ssl;
        server_name secure.example.com;
        ssl_certificate /etc/ssl/cert.pem;
        ssl_certificate_key /etc/ssl/key.pem;
        root /var/www/secure;
    }
}
`
	vhosts := ParseNginxVhosts(text, "/etc/nginx/nginx.conf")
	if len(vhosts) != 2 {
		t.Fatalf("got %d: %+v", len(vhosts), vhosts)
	}
	v0 := vhosts[0]
	if v0.Listen != "80" {
		t.Fatalf("listen: %q", v0.Listen)
	}
	if v0.ServerName != "example.com www.example.com" {
		t.Fatalf("server_name: %q", v0.ServerName)
	}
	if v0.Root != "/var/www/html" {
		t.Fatalf("root: %q", v0.Root)
	}
	if v0.SSL {
		t.Fatal("first block should not be ssl")
	}
	v1 := vhosts[1]
	if !v1.SSL {
		t.Fatal("second block should be ssl")
	}
	if v1.Root != "/var/www/secure" {
		t.Fatalf("root2: %q", v1.Root)
	}
}

func TestParseNginxVhostsNested(t *testing.T) {
	// location/if blocks inside server must not close the vhost
	text := `server {
    listen 8090;
    server_name deep;
    location /api {
        proxy_pass http://127.0.0.1:30081;
        if ($request_method = OPTIONS) {
            add_header X-Debug 1;
        }
    }
    root /srv/deep;
}
`
	vhosts := ParseNginxVhosts(text, "/etc/nginx/sites-enabled/deep")
	if len(vhosts) != 1 {
		t.Fatalf("got %d", len(vhosts))
	}
	if vhosts[0].Root != "/srv/deep" {
		t.Fatalf("root after nested blocks: %q", vhosts[0].Root)
	}
	if vhosts[0].Listen != "8090" {
		t.Fatalf("listen: %q", vhosts[0].Listen)
	}
}

func TestParseNginxVhostsComments(t *testing.T) {
	text := `# top comment
server { # inline
    listen 80; # the port
    server_name cmt.test;
}
`
	vhosts := ParseNginxVhosts(text, "/x")
	if len(vhosts) != 1 || vhosts[0].ServerName != "cmt.test" || vhosts[0].Listen != "80" {
		t.Fatalf("got %+v", vhosts)
	}
}

func TestValidAction(t *testing.T) {
	if ValidAction("test") != nil || ValidAction("reload") != nil || ValidAction("restart") != nil {
		t.Fatal("valid actions rejected")
	}
	if ValidAction("stop") == nil {
		t.Fatal("stop accepted")
	}
}
