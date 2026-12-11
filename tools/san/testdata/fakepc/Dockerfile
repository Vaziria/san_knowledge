# A stand-in e2e PC for tools/san's opt-in test (fakepc_test.go): Ubuntu with
# sshd (password login for user pdc), the docker CLI talking to the host's
# docker through its socket, flock and setsid. Its home sits at the same path
# inside the container and on the docker host (/var/lib/sk-fakepc), so the
# `docker run -v` that run.sh does mounts the right folders.
FROM docker:28-cli AS cli

FROM ubuntu:24.04
RUN apt-get update \
 && apt-get install -y --no-install-recommends openssh-server util-linux coreutils tar gzip ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /run/sshd
COPY --from=cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=cli /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
RUN useradd -M -d /var/lib/sk-fakepc/home/pdc -s /bin/bash pdc \
 && echo 'pdc:fakepc-password' | chpasswd \
 && printf 'PasswordAuthentication yes\nPermitRootLogin no\nUsePAM yes\n' > /etc/ssh/sshd_config.d/fakepc.conf
COPY entrypoint.sh /entrypoint.sh
ENTRYPOINT ["bash", "/entrypoint.sh"]
