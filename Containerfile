FROM docker.io/library/debian:13-slim
ENV LANG=C.UTF-8
COPY packages/base.txt packages/extra.txt /tmp/packages/
RUN set -eu; export DEBIAN_FRONTEND=noninteractive; \
    printf '#!/bin/sh\nexit 101\n' >/usr/sbin/policy-rc.d; chmod +x /usr/sbin/policy-rc.d; \
    apt-get update; \
    sed 's/#.*//; /^[[:space:]]*$/d' /tmp/packages/*.txt | xargs -r apt-get install -y --no-install-recommends; \
    rm -rf /var/lib/apt/lists/* /tmp/packages; \
    groupadd -g 1000 dev; useradd -m -u 1000 -g 1000 -s /bin/bash dev; \
    groupadd safe-rdp-users; usermod -aG safe-rdp-users dev; \
    mkdir -p /workspace /references; chown dev:dev /workspace /references; \
    sed -ri 's/^port=3389$/port=tcp:\/\/127.0.0.1:3389/; s/^security_layer=.*/security_layer=tls/; s/^crypt_level=.*/crypt_level=high/; s/^certificate=.*/certificate=\/run\/xrdp\/safe-space.crt/; s/^key_file=.*/key_file=\/run\/xrdp\/safe-space.key/; s/^rdpdr=.*/rdpdr=false/' /etc/xrdp/xrdp.ini; \
    sed -ri 's/^MaxSessions=.*/MaxSessions=1/; s/^AllowRootLogin=.*/AllowRootLogin=false/; s/^TerminalServerUsers=.*/TerminalServerUsers=safe-rdp-users/; s/^AlwaysGroupCheck=.*/AlwaysGroupCheck=true/; s/^EnableUserWindowManager=.*/EnableUserWindowManager=false/; s/^KillDisconnected=.*/KillDisconnected=false/; s/^DisconnectedTimeLimit=.*/DisconnectedTimeLimit=0/' /etc/xrdp/sesman.ini; \
    sed -i '/^\[Xvnc\]/,$d' /etc/xrdp/xrdp.ini; \
    grep -Fx 'port=tcp://127.0.0.1:3389' /etc/xrdp/xrdp.ini; \
    grep -Fx 'security_layer=tls' /etc/xrdp/xrdp.ini; \
    grep -Fx 'MaxSessions=1' /etc/xrdp/sesman.ini; \
    printf '\nexport PATH="$HOME/go/bin:$HOME/.local/bin:$PATH"\n' >/etc/profile.d/safe-space.sh
COPY container/entrypoint.sh /usr/local/bin/safe-space-entrypoint
COPY container/startwm.sh /etc/xrdp/startwm.sh
COPY container/desktop-session.sh /usr/local/bin/safe-space-session
RUN chmod 0755 /usr/local/bin/safe-space-entrypoint /usr/local/bin/safe-space-session /etc/xrdp/startwm.sh
EXPOSE 3389/tcp
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD nc -z 127.0.0.1 3389 || exit 1
ENTRYPOINT ["/usr/local/bin/safe-space-entrypoint"]
