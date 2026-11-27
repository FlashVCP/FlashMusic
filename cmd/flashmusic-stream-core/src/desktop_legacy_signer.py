"""Request-scoped compatibility with the legacy native signer.

Current guest search, SDK playback and account signing have independent paths.
A native emulator failure must not terminate those paths or offline playback.
The old signer is retained for legacy requests, started once and never respawned
after an uncertain outcome. No system security policy is modified.
"""
import json
from pathlib import Path
import subprocess
import threading


class LegacySigningUnavailable(RuntimeError):
    """Local signer unavailable, distinct from an upstream refusal or timeout."""


class LegacySigner:
    def __init__(self, root, data, wait, drain, spawn=subprocess.Popen):
        self.root, self.data = Path(root), Path(data)
        self.wait, self.drain, self.spawn = wait, drain, spawn
        self.process = None
        self.attempted = False
        self.port = None
        self.lock = threading.RLock()

    def record(self, state):
        try:
            target = self.data / 'legacy-signer-status.json'
            temp = target.with_suffix('.tmp')
            if any(p.is_symlink() or p.exists() and p.stat().st_nlink != 1 for p in (target, temp)):
                return
            code = self.process.poll() if self.process is not None else None
            temp.write_text(json.dumps({'state': state, 'exitCode': code,
                                        'contentServicePreserved': True}), encoding='utf8')
            temp.replace(target)
        except OSError:
            pass

    def ensure(self):
        with self.lock:
            if self.process is not None and self.process.poll() is None and self.port is not None:
                return self.port
            if self.attempted:
                self.record('unavailable')
                raise LegacySigningUnavailable('Legacy signing unavailable; independent playback remains available')
            self.attempted = True
            try:
                self.process = self.spawn(
                    [str(self.root / 'jre/bin/java.exe'), '-Djava.net.preferIPv4Stack=true',
                     '--add-opens', 'java.base/java.lang=ALL-UNNAMED', '-Xmx512m',
                     '-XX:+ExitOnOutOfMemoryError', '-cp', 'unidbg-sign.jar',
                     'com.hongguo.sign.FqTrace', 'serve', '0'],
                    cwd=self.root / 'sign', stdin=subprocess.DEVNULL,
                    stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                    creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
                threading.Thread(target=self.drain, args=(self.process.stdout,), daemon=True).start()
                self.port = self.wait(self.process)
                self.record('ready')
                return self.port
            except Exception:
                self.record('unavailable')
                self.close()
                raise LegacySigningUnavailable('Legacy signing unavailable; independent playback remains available') from None

    def install(self, client):
        original = client.sign
        def sign(url, headers):
            # Serialize initialization and native calls. This also prevents a
            # second caller from entering a native process already known dead.
            with self.lock:
                client.SIGN_SERVERS = ['http://127.0.0.1:' + str(self.ensure())]
                try:
                    return original(url, headers)
                except Exception:
                    if self.process is not None and self.process.poll() is not None:
                        self.record('unavailable')
                        raise LegacySigningUnavailable('Legacy signer exited; independent playback remains available') from None
                    raise
        client.sign = sign
        self.record('not-needed')

    def close(self):
        with self.lock:
            if self.process is not None:
                if self.process.poll() is None:
                    self.process.terminate()
                try:
                    self.process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    self.process.kill()
                    self.process.wait(timeout=5)
