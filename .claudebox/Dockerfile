FROM claudebox-agent:latest

# Go (latest stable)
USER root
RUN curl -fsSL https://go.dev/dl/go1.24.1.linux-$(dpkg --print-architecture).tar.gz \
    | tar -C /usr/local -xz
USER agent

ENV PATH="/usr/local/go/bin:/home/agent/go/bin:${PATH}"
