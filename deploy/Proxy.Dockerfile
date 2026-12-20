FROM ghcr.io/xtls/xray-core@sha256:9812e382e229e9ed63fd179bf1a4e3fe244c12ff3ae4fd8128745d79c87575ab AS upstream
FROM scratch
COPY --from=upstream /usr/local/bin/xray /xray
USER 18428:18428
ENTRYPOINT ["/xray","run","-c","/run/secrets/proxy.json"]
