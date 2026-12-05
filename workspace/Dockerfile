# AI workspace image: Claude Code in a tmux session, with git and the Docker CLI, plus `orch`, a small
# helper for the Orchestrator API. Multi-arch: docker buildx build --platform linux/amd64,linux/arm64 -f workspace/Dockerfile workspace
# Optional feature; see docs/AI_WORKSPACE.md.
FROM docker:27-cli AS docker

FROM node:22-bookworm-slim
ARG CLAUDE_CODE_VERSION=latest
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      git tmux curl jq ca-certificates openssh-client openssh-server sudo less procps ripgrep \
    && rm -rf /var/lib/apt/lists/*
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
RUN npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} && npm cache clean --force

# Optional SSH (off unless ORCH_SSH_KEYS is set; see ws-sshd). Debian starts no sshd by itself.
RUN rm -f /etc/ssh/ssh_host_*_key* && mkdir -p /run/sshd

# The `node` user of the base image becomes the workspace user.
RUN usermod -l claude -d /home/claude -m node && groupmod -n claude node \
    && mkdir -p /home/claude/workspace /home/claude/.claude && chown -R claude:claude /home/claude \
    && echo 'claude ALL=(root) NOPASSWD: /usr/local/bin/ws-docker-group' > /etc/sudoers.d/claude && chmod 0440 /etc/sudoers.d/claude
COPY ws-entrypoint.sh /usr/local/bin/ws-entrypoint
COPY ws-docker-group.sh /usr/local/bin/ws-docker-group
COPY orch.sh /usr/local/bin/orch
COPY ws-claude.sh /usr/local/bin/ws-claude
COPY ws-sshd.sh /usr/local/bin/ws-sshd
COPY bashrc /home/claude/.bashrc
COPY tmux.conf /home/claude/.tmux.conf
RUN chmod 0755 /usr/local/bin/ws-entrypoint /usr/local/bin/ws-docker-group /usr/local/bin/orch /usr/local/bin/ws-claude /usr/local/bin/ws-sshd && chown claude:claude /home/claude/.bashrc /home/claude/.tmux.conf

USER claude
WORKDIR /home/claude/workspace
# Config lives inside the .claude volume so sign-in and settings survive a redeploy.
# Updates install into the .claude volume (see ws-claude), which comes first on PATH. Claude's own
# in-process updater is off: it cannot write to the image and must not change a session under you.
ENV HOME=/home/claude CLAUDE_CONFIG_DIR=/home/claude/.claude TERM=xterm-256color \
    DISABLE_AUTOUPDATER=1 PATH=/home/claude/.claude/cli/bin:$PATH
VOLUME ["/home/claude/workspace", "/home/claude/.claude"]
ENTRYPOINT ["/usr/local/bin/ws-entrypoint"]
