FROM alpine:3.23
RUN apk add --no-cache 'openvpn~2.6' nftables
COPY start.sh /usr/local/bin/start-site-vpn
RUN chmod 0755 /usr/local/bin/start-site-vpn
ENTRYPOINT ["/usr/local/bin/start-site-vpn"]
