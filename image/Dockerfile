# Stage B image builder (ADR-0003, PRD §6). Every package comes from one
# snapshot.debian.org date, so a rebuild gets the same versions.
FROM debian:trixie@sha256:a6a49c76a9f57125e5351d1fabd20e68b6ee5a0d4a2346dc95e793f240f081c9

ARG SNAPSHOT=20261215T000000Z
RUN rm -f /etc/apt/sources.list.d/* \
 && echo "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/${SNAPSHOT} trixie main" > /etc/apt/sources.list \
 && echo "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian-security/${SNAPSHOT} trixie-security main" >> /etc/apt/sources.list \
 && apt-get -o Acquire::Retries=5 update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      shim-signed grub-efi-amd64-signed linux-image-amd64 \
      stress-ng stressapptest memtester busybox-static kmod \
      xorriso mtools dosfstools fdisk cpio zstd \
 && rm -rf /var/lib/apt/lists/*

COPY . /src/image
ENTRYPOINT ["/src/image/build.sh"]
