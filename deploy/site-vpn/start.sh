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

alert_input=
alert_output=
alert_block_other_interfaces=
if [ -s "$hub/alert-ingress" ]; then
    read -r alert_ip alert_subnet alert_port < "$hub/alert-ingress"
    case "$alert_ip" in ''|*[!0-9.]*) exit 1 ;; esac
    case "$alert_subnet" in ''|*[!0-9./]*) exit 1 ;; esac
    case "$alert_port" in ''|*[!0-9]*) exit 1 ;; esac
    if [ "$alert_port" -lt 1 ] || [ "$alert_port" -gt 65535 ]; then
        echo 'Invalid GVA alert port' >&2
        exit 1
    fi
    alert_input="iifname \"tun-gva-site\" ip saddr $alert_subnet ip daddr $alert_ip tcp dport $alert_port ct state new accept"
    alert_output="oifname \"tun-gva-site\" ip saddr $alert_ip ip daddr $alert_subnet tcp sport $alert_port ct state established accept"
    alert_block_other_interfaces="iifname != \"tun-gva-site\" ip daddr $alert_ip tcp dport $alert_port drop"
fi

site_input=
site_output=
site_block_other_interfaces=
if [ -s "$hub/site-ingress" ]; then
    read -r hub_ip vpn_subnet control_port issuer_port < "$hub/site-ingress"
    case "$hub_ip" in ''|*[!0-9.]*) exit 1 ;; esac
    case "$vpn_subnet" in ''|*[!0-9./]*) exit 1 ;; esac
    for port in "$control_port" "$issuer_port"; do
        case "$port" in ''|*[!0-9]*) exit 1 ;; esac
        if [ "$port" -lt 1 ] || [ "$port" -gt 65535 ] || [ "$port" -eq "$site_port" ]; then exit 1; fi
    done
    if [ "$control_port" -eq "$issuer_port" ]; then exit 1; fi
    ports="{ $control_port, $issuer_port }"
    site_input="iifname \"tun-gva-site\" ip saddr $vpn_subnet ip daddr $hub_ip tcp dport $ports ct state new accept"
    site_output="oifname \"tun-gva-site\" ip saddr $hub_ip ip daddr $vpn_subnet tcp sport $ports ct state established accept"
    site_block_other_interfaces="iifname != \"tun-gva-site\" ip daddr $hub_ip tcp dport $ports drop"
fi

# Install before opening the VPN. Apply the complete change atomically, and scope it
# to the dedicated TUN device, so it also works with host IP forwarding enabled.
nft -f - <<EOF
destroy table inet gva_site_vpn
table inet gva_site_vpn {
    chain input {
        type filter hook input priority -50; policy accept;
        $alert_block_other_interfaces
        $site_block_other_interfaces
        iifname "tun-gva-site" ct state established accept
        $alert_input
        $site_input
        iifname "tun-gva-site" drop
    }
    chain output {
        type filter hook output priority -50; policy accept;
        oifname "tun-gva-site" tcp dport $site_port ct state { new, established } accept
        $alert_output
        $site_output
        oifname "tun-gva-site" drop
    }
    chain forward {
        type filter hook forward priority -50; policy accept;
        iifname "tun-gva-site" drop
        oifname "tun-gva-site" drop
    }
}
EOF

if [ -d /run/gva-vpn-control ]; then
    umask 0007
    set -- --config "$hub/server.conf" \
        --config /run/gva-vpn-control/settings.conf \
        --management /run/gva-vpn-control/management.sock unix
    if grep -qx 'proto udp4' "$hub/server.conf"; then
        set -- "$@" --explicit-exit-notify 1
    fi
    exec openvpn "$@"
fi

exec openvpn --config "$hub/server.conf"
