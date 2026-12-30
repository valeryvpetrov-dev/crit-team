"""Assemble the static playground from tracked Crit UI assets only."""
import base64
import gzip
import hashlib
import json
from pathlib import Path
import re
import sys

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
WEB = ROOT / 'web'
PLUGINS = ROOT / 'plugins'
INBOX = PLUGINS / 'inbox'
out = Path(sys.argv[1])
out.mkdir(parents=True, exist_ok=False)
repo = 'https://github.com/valeryvpetrov-dev/crit-team'
policy = ("default-src 'none'; script-src 'self' SCRIPT_HASHES 'wasm-unsafe-eval'; "
          "style-src 'self' 'unsafe-inline'; worker-src 'self' blob:; img-src 'self' data: blob:; "
          "font-src 'self' data:; connect-src 'none'; base-uri 'none'; form-action 'none'")
head = f'''<meta http-equiv="Content-Security-Policy" content="{policy}">
<meta name="referrer" content="no-referrer">
<link rel="stylesheet" href="demo.css">
<script src="cases.js"></script><script src="demo.js"></script>'''


def replace(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f'Check demo integration point: {old}')
    return text.replace(old, new)


def copy(path, name=None):
    if path.is_symlink() or not path.is_file():
        raise ValueError(path)
    (out / (name or path.name)).write_bytes(path.read_bytes())


def page(path):
    html = path.read_text()
    html = re.sub(r'<link [^>]*(?:fonts\.googleapis|fonts\.gstatic|site\.webmanifest|custom\.css)[^>]*>', '', html)
    scripts = re.findall(r'<script>(.*?)</script>', html, re.DOTALL)
    hashes = [base64.b64encode(hashlib.sha256(code.encode()).digest()).decode() for code in scripts]
    trusted = ' '.join(f"'sha256-{value}'" for value in hashes)
    return replace(html, '<head>', '<head>\n' + head.replace('SCRIPT_HASHES', trusted))


def notices():
    """Collect license texts for the vendored runtime and its locked packages."""
    packages = json.loads((ROOT / 'package-lock.json').read_text())['packages']
    pending = ['dompurify', 'markdown-it', '@sanity/diff-match-patch', '@pierre/diffs', 'shiki']
    seen = set()
    while pending:
        name = pending.pop()
        if name in seen:
            continue
        seen.add(name)
        key = 'node_modules/' + name
        package = packages[key]
        for dependency in package.get('dependencies', {}):
            nested = name + '/node_modules/' + dependency
            pending.append(nested if 'node_modules/' + nested in packages else dependency)
        folder = ROOT / key
        metadata = folder / 'package.json'
        if not metadata.is_file() or json.loads(metadata.read_text())['version'] != package['version']:
            raise ValueError(f'Run npm ci --ignore-scripts to install the locked version of {name}')
        yield f"{metadata.parent.name if '/node_modules/' in name else name} {package['version']} ({package['license']})"
        if name == 'lru_map':
            text = (folder / 'README.md').read_text().split('# MIT license', 1)[1]
            if 'Permission is hereby granted' not in text:
                raise ValueError(f'Missing license for {name}')
            yield text
            continue
        files = sorted(f for f in folder.iterdir()
                       if f.name.lower().startswith(('license', 'licence', 'notice', 'copyright')))
        if not any(f.name.lower().startswith(('license', 'licence')) for f in files):
            raise ValueError(f'Missing license for {name}')
        for file in files:
            if file.is_symlink() or not file.is_file() or not file.stat().st_size:
                raise ValueError(file.name)
            yield file.read_text()


(out / 'THIRD-PARTY-NOTICES.txt').write_text('\n\n'.join(notices()))
for name in ['demo.css', 'demo.js', 'cases.js']:
    copy(HERE / name)
copy(ROOT / 'LICENSE')
copy(ROOT / 'ASSETS-PROVENANCE.txt')
(out / '.nojekyll').touch()
review = page(WEB / 'index.html')
(out / 'review.html').write_text(review)
for name in set(re.findall(r"""(?:href=|src=|\.src = )['"]([a-z0-9.-]+\.(?:png|svg|js|css))['"]""",
                           review.split('var isLive')[0] + review.split('// Code-review chrome')[1])):
    if name not in {'cases.js', 'demo.js', 'demo.css'}:
        copy(WEB / name)
(out / 'pierre').mkdir()
for path in (WEB / 'pierre').glob('*.js.gz'):
    if path.is_symlink():
        raise ValueError(path)
    (out / 'pierre' / path.stem).write_bytes(gzip.decompress(path.read_bytes()))
copy(WEB / 'pierre/languages.json', 'pierre/languages.json')

# Only rewrite module locations in the generated copy, never in the app.
shared = replace((WEB / 'crit-shared.js').read_text(),
                 "Agent notified. Copy the prompt below if it wasn't listening.",
                 "Saved in this tab. No agent was contacted.")
(out / 'crit-shared.js').write_text(shared)
team = replace((WEB / 'crit-team.js').read_text(), "'/api/team/reactions.js'", "'./reactions.js'")
team = replace(team, "'/api/team/extensions/' + encodeURIComponent(name)",
               "'./' + encodeURIComponent(name) + '.js'")
team = replace(team, 'CritReviewDelivery.mount({container,', 'CritReviewDelivery.mount({container, decisionBar:true,')
(out / 'crit-team.js').write_text(team)
copy(PLUGINS / 'reactions/reactions.js')
for name in ['review-delivery', 'review-shortcuts', 'review-editor']:
    copy(PLUGINS / name / 'plugin.js', name + '.js')
copy(PLUGINS / 'review-sequence/plugin.js', 'sequence.js')
for name in ['inbox.css', 'theme.js']:
    copy(INBOX / name)
inbox = page(INBOX / 'index.html').replace('href="/plugins/', f'href="{repo}/blob/team-fork/plugins/')
inbox = inbox.replace('src="/', 'src="').replace('href="/', 'href="')
inbox = replace(inbox, '<script defer src="browser.js"></script>', '')
(out / 'index.html').write_text(inbox)
script = (INBOX / 'inbox.js').read_text()
# Never consume real access keys, localhost links or provider URLs in the demo.
start = script.index('const key = new URLSearchParams(location.hash')
end = script.index('function inboxHandoff', start)
script = script[:start] + "const authorization = () => '';\n" + script[end:]
start = script.index('function safeLocal(value)')
end = script.index('function button(', start)
script = script[:start] + 'const safeLocal = window.demoReviewLink;\n' + script[end:]
# Reuse Inbox's priority, project filtering and continuation dialog. Pages
# navigates in one tab and cannot run the local viewer's frame handoff.
script = replace(script, "showReview(fresh, fresh.scope || 'layer');",
                 "const url = safeLocal(fresh.url); if (url) location.replace(url);")
script = replace(script, '\nreload();\n', '\n' + (HERE / 'continuation.js').read_text() + '\nreload();\n')
(out / 'inbox.js').write_text(script)
