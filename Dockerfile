FROM gcr.io/distroless/static:nonroot
ARG TARGETPLATFORM
LABEL org.opencontainers.image.authors="Hsn723" \
      org.opencontainers.image.title="kin-cd" \
      org.opencontainers.image.source="https://github.com/hsn723/kin-cd"
WORKDIR /
COPY $TARGETPLATFORM/kin-cd /
COPY LICENSE /LICENSE
USER 65532:65532

ENTRYPOINT ["/kin-cd"]
