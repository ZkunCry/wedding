#!/usr/bin/env bash
set -euo pipefail
domain=nastasia-evgeny-wedding.site
ip=87.242.117.21
acme=/etc/wedding/acme
root=/var/www/wedding-acme
conf=/etc/nginx/conf.d/wedding-domain.conf
template=/opt/wedding/deploy/nginx.conf.in
image=certbot/certbot@sha256:c23159d30afdd9c97960578aa4654f5901de6cae394958f894074dedd55e599d
work=$(mktemp -d)
trap 'rm -f "$work/new" "$work/old"; rmdir "$work"' EXIT
exec 9>/run/wedding-domain.lock
flock -n 9 || exit 0

render() {
    cat <<EOF
server {
    listen 80;
    server_name $domain www.$domain;
    access_log off;
    location ^~ /.well-known/acme-challenge/ { root $root; }
    location / { return 308 https://$domain\$request_uri; }
}
EOF
    if [[ -s $acme/live/$domain/fullchain.pem ]]; then
        sed -n '/listen 443 ssl default_server;/,$p' "$template" |
          sed -e '1i server {' -e 's/ ssl default_server;/ ssl;/' -e "s/@HOST@/$domain/g;s/@CERT@/$domain/g"
        if [[ -s $acme/live/www.$domain/fullchain.pem ]]; then
            cat <<EOF
server {
    listen 443 ssl;
    server_name www.$domain;
    ssl_certificate $acme/live/www.$domain/fullchain.pem;
    ssl_certificate_key $acme/live/www.$domain/privkey.pem;
    access_log off;
    return 308 https://$domain\$request_uri;
}
EOF
        fi
    fi
}

apply_config() {
    render > "$work/new"
    if cmp -s "$work/new" "$conf"; then return 0; fi
    if [[ -e $conf ]]; then cp "$conf" "$work/old"; fi
    install -m 644 "$work/new" "$conf"
    if ! nginx -t || ! systemctl reload nginx; then
        if [[ -e $work/old ]]; then install -m 644 "$work/old" "$conf"; else rm -f "$conf"; fi
        exit 1
    fi
    sleep 1
}

apply_config
for host in "$domain" "www.$domain"; do
    if [[ ! -s $acme/live/$host/fullchain.pem ]]; then
        if ! python3 - "$host" "$ip" <<'PY'
import socket, sys
try:
    addresses = {s[4][0] for s in socket.getaddrinfo(sys.argv[1], 443)}
except socket.gaierror:
    addresses = set()
print(sys.argv[1], sorted(addresses))
sys.exit(addresses != {sys.argv[2]})
PY
        then exit 0; fi
        docker run --rm -v "$acme:/etc/letsencrypt" -v "$root:$root" "$image" certonly \
          --non-interactive --webroot -w "$root" --cert-name "$host" -d "$host"
        apply_config
    fi
    curl -fsS --max-time 10 --resolve "$host:443:127.0.0.1" "https://$host/" -o /dev/null
done
systemctl disable --now wedding-domain.timer
