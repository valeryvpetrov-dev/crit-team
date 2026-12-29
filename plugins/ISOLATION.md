# Executable plugin isolation

Use isolation for local plugins that take one JSON request on stdin and return one JSON response on stdout. Enable it by plugin name and check the active policy with the privacy report.

```sh
crit-team plugins enable file-guide
crit-team privacy isolate file-guide on
crit-team privacy
```

A plugin must already be available under that name. Use `off` to remove its isolation requirement.

## Access inside the sandbox

- **Inputs.** The plugin still receives its normal request, including any code or review data covered by its operation. It can read its executable, standard system runtime files and regular files named by absolute path in its configured arguments. Packaged Python plugins can also read their handler file. Run plugins from a trusted path and review their arguments before granting access to a file.
- **Working directory and writes.** The working directory, home directory and temporary files use a fresh workspace for each call. Packaged plugins receive temporary state in that workspace. Plugins that persist data across calls need regular execution.
- **Environment.** The sandbox supplies a fixed system `PATH`, locale and workspace paths. It drops the configured environment passthrough, including tokens, proxy settings and XDG directories.
- **Network.** Isolated plugins cannot connect to HTTP servers, local listeners or host Unix sockets. This includes providers or helpers launched by the plugin. Plugins that need a network service, an agent socket, repository files or credentials need access outside this mode.

## System requirements

- **macOS** uses the system `/usr/bin/sandbox-exec`. Python plugins can use the Apple interpreter supplied by Xcode or Command Line Tools. Homebrew Python can use the libraries in its interpreter version's directory. Dependencies elsewhere may fail to load. Apple's sandbox facility can change with macOS updates.
- **Linux** uses `/usr/bin/bwrap` (Bubblewrap) on x86-64 or ARM64. It requires working user and network namespaces and seccomp. On Ubuntu with restricted user namespaces, load the distribution’s `bwrap-userns-restrict` AppArmor profile. Use `/usr/bin/python3` for Python plugins. User-installed runtimes and dependencies outside the standard system paths may fail to load.
- **Other hosts** cannot run a plugin with isolation required. Crit Team returns an error when the sandbox cannot start.

Packaged Python handlers run with the system interpreter in isolation. The setting applies to the plugin operation and its descendants. It does not cover `workflow launch`, `agent_cmd` or hooks. A child process may outlive cancellation and remains subject to OS restrictions. Browser plugins run under the review page's browser permissions. Tools and scripts started outside Crit Team use their own permissions. The mode still relies on the host OS and does not provide CPU or memory quotas. Review plugin code and the data sent to its operation before enabling it.
