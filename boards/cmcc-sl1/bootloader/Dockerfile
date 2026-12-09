FROM debian:12-slim
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev make bc bison flex libssl-dev libelf-dev xz-utils cpio lz4 device-tree-compiler u-boot-tools && rm -rf /var/lib/apt/lists/*
RUN apt-get update && apt-get install -y --no-install-recommends python3 python3-setuptools python3-pyelftools python3-dev swig libgnutls28-dev uuid-dev pkg-config libfdt-dev zlib1g-dev gnutls-bin efitools openssl bzip2 bsdextrautils && rm -rf /var/lib/apt/lists/*
