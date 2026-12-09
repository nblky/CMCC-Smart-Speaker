FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    bc bison build-essential flex gcc-aarch64-linux-gnu libelf-dev \
    libssl-dev patch xz-utils \
    && rm -rf /var/lib/apt/lists/*
