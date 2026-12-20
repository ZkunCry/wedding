FROM scratch
WORKDIR /app
COPY --chmod=0555 wedding /app/wedding
COPY dist/ /app/dist/
USER 18427:18427
ENTRYPOINT ["/app/wedding"]
