# Include inside a dedicated TLS server with no other locations.
# Define the fedispan_app upstream separately. Keep federation egress blocked.
# Do not combine with the invitation or administration server.
if ($http_host != $server_name) { return 400; }
if ($request_method !~ ^(GET|HEAD)$) { return 405; }
if ($request_uri !~ "^/(actor|[.]well-known/(webfinger|nodeinfo)|nodeinfo/2[.]1)?([?].*)?$") { return 404; }

location ~ "^/(actor|[.]well-known/(webfinger|nodeinfo)|nodeinfo/2[.]1)?$" {
    proxy_pass http://fedispan_app;
    proxy_set_header Host $http_host;
    proxy_set_header Connection "";
    proxy_pass_request_body off;
    proxy_set_header Content-Length "";
    proxy_set_header Transfer-Encoding "";
    proxy_read_timeout 10s;
}
location / { return 404; }
