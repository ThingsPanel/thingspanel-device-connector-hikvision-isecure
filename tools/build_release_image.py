#!/usr/bin/env python3
"""Cross-compile from the source checkout and build a bounded runtime image without module downloads in Docker."""
import argparse,hashlib,json,os,pathlib,shutil,subprocess,tempfile
ROOT=pathlib.Path(__file__).resolve().parents[1]
def main():
 p=argparse.ArgumentParser();p.add_argument('--image',required=True);p.add_argument('--arch',choices=['arm64','amd64'],required=True);p.add_argument('--ca-from-image',required=True);p.add_argument('--evidence',type=pathlib.Path,required=True);args=p.parse_args()
 revision=subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip()
 if subprocess.check_output(['git','status','--porcelain'],cwd=ROOT,text=True).strip():raise SystemExit('Commit the reviewed source before building a release image')
 with tempfile.TemporaryDirectory(prefix='hikvision-isecure-image-') as temp:
  d=pathlib.Path(temp)
  subprocess.run(['go','build','-p','2','-trimpath','-ldflags=-s -w','-o',str(d/'connector'),'.'],cwd=ROOT,env={**os.environ,'GOOS':'linux','GOARCH':args.arch,'CGO_ENABLED':'0','GOMAXPROCS':'2'},check=True)
  for name in ['LICENSE','THIRD_PARTY_NOTICES.md']:shutil.copy2(ROOT/name,d/name)
  shutil.copytree(ROOT/'licenses',d/'licenses');shutil.copy2(ROOT/'Dockerfile.runtime',d/'Dockerfile')
  with (d/'ca-certificates.crt').open('wb') as out:subprocess.run(['docker','run','--rm','--network','none','--memory','32m','--cpus','0.25','--entrypoint','/bin/cat',args.ca_from_image,'/etc/ssl/certs/ca-certificates.crt'],stdout=out,check=True)
  subprocess.run(['docker','build','--network=none','--platform','linux/'+args.arch,'--build-arg','SOURCE_REVISION='+revision,'-t',args.image,str(d)],check=True)
  image=json.loads(subprocess.check_output(['docker','image','inspect',args.image]))[0]
  args.evidence.parent.mkdir(parents=True,exist_ok=True);args.evidence.write_text(json.dumps({'source_commit':revision,'architecture':args.arch,'image_id':image['Id'],'local_image':args.image,'binary_sha256':hashlib.sha256((d/'connector').read_bytes()).hexdigest(),'ca_source_image':args.ca_from_image,'build_method':'host Go cross-compile from clean commit; offline runtime image'},indent=2)+'\n')
if __name__=='__main__':main()
