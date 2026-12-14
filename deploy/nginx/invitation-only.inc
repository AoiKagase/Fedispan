# Include alone in a dedicated TLS server with one canonical server_name.
# In http context define:
# limit_req_zone $binary_remote_addr zone=fedispan_inbox:10m rate=5r/s;
# upstream fedispan_app { server 127.0.0.1:8080; }
if ($http_host != $server_name) { return 400; }
client_max_body_size 256k;
proxy_http_version 1.1;
proxy_set_header Host $http_host;
proxy_set_header Connection "";
proxy_read_timeout 45s;
proxy_cache off;

location = /inbox {
    if ($request_method !~ ^(GET|HEAD|POST)$) { return 405; }
    limit_req zone=fedispan_inbox burst=20 nodelay;
    limit_req_status 429;
    proxy_pass http://fedispan_app;
}

location ~ "^/(actor|[.]well-known/(webfinger|nodeinfo)|nodeinfo/2[.]1|outbox|followers|following|activities/[0-9a-f]{64}|icons/[0-9a-f]{64}|assets/application[.](css|js))?$" {
    if ($request_method !~ ^(GET|HEAD)$) { return 405; }
    proxy_pass http://fedispan_app;
}

location / { return 404; }
