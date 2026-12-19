# The released image. GoReleaser puts the binaries it built for the archives
# into the build context, one directory per platform, so the image and the
# archives contain the same bytes. The mock provider isn't in it: it signs a
# token for anyone. deploy/Dockerfile builds the image of the local stack.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/aigw /aigw
ENTRYPOINT ["/aigw"]
