#!/usr/bin/env python3
"""Local gate only: never publishes or modifies the Resource Center."""
import json,pathlib,re,sys
ROOT=pathlib.Path(__file__).resolve().parents[1]
def check(e):
    required=['unit_race','native_e2e','container','platform_install','platform_readback','real_upstream','online_api_official','licenses']
    missing=[name for name in required if e.get(name) is not True]
    if not re.fullmatch(r'[0-9a-f]{40}',e.get('source_commit','')):missing.append('source_commit')
    if not re.fullmatch(r'[A-Za-z0-9./_-]+@sha256:[0-9a-f]{64}',e.get('image','')):missing.append('immutable_image')
    if not e.get('architectures') or any(a not in ['linux/amd64','linux/arm64'] for a in e.get('architectures',[])):missing.append('architectures')
    for name in ['target_isecure_version','official_api_evidence','platform_install_receipt','real_upstream_receipt']:
        if not isinstance(e.get(name),str) or not e[name].strip():missing.append(name)
    return missing
if __name__=='__main__':
    path=pathlib.Path(sys.argv[1]) if len(sys.argv)>1 else ROOT/'docs/release-evidence.json'
    e=json.loads(path.read_text()) if path.exists() else {}
    missing=check(e)
    print(json.dumps({'ready':not missing,'missing':missing,'action':'hold publication' if missing else 'review fixed manifest, then submit under contributor identity'},ensure_ascii=False,indent=2))
    sys.exit(bool(missing))
