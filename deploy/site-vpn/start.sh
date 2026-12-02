#!/bin/sh
set -eu

hub=/etc/openvpn/site-hub
site_port=$(cat "$hub/site-port")
case "$site_port" in
    ''|*[!0-9]*) echo 'Invalid Nightingale tunnel port' >&2; exit 1 ;;
esac
if [ "$site_port" -lt 1 ] || [ "$site_port" -gt 65535 ]; then
    echo 'Invalid Nightingale tunnel port' >&2
    exit 1
fi

# Install before opening the VPN. Apply the complete change atomically, and scope it
# to the dedicated TUN device, so it also works with host IP forwarding enabled.
nft -f - <<EOF
destroy table inet gva_site_vpn
table inet gva_site_vpn {
    chain input {
        type filter hook input priority -50; policy accept;
        iifname "tun-gva-site" ct state established accept
        iifname "tun-gva-site" drop
    }
    chain output {
        type filter hook output priority -50; policy accept;
        oifname "tun-gva-site" tcp dport $site_port ct state { new, established } accept
        oifname "tun-gva-site" drop
    }
    chain forward {
        type filter hook forward priority -50; policy accept;
        iifname "tun-gva-site" drop
        oifname "tun-gva-site" drop
    }
}
EOF

exec openvpn --config "$hub/server.conf"
