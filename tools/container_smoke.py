#!/usr/bin/env python3
"""Build and smoke-test a new isolated candidate container, cleaning only this run's resources."""
import argparse,json,pathlib,socket,subprocess,tempfile,time,urllib.request,uuid
ROOT=pathlib.Path(__file__).resolve().parents[1]
def run(*args):
    p=subprocess.run(args,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,check=True)
    return p.stdout.strip()
def main():
    parser=argparse.ArgumentParser();parser.add_argument('--keep-image',action='store_true');parser.add_argument('--image');parser.add_argument('--evidence',type=pathlib.Path);args=parser.parse_args()
    # Fail before creating anything if the daemon is unavailable. Never restart shared Docker.
    run('docker','info','--format','{{.ServerVersion}}')
    name='hikvision-isecure-smoke-'+uuid.uuid4().hex[:8];volume=name+'-state';image=args.image or name+':candidate'
    with socket.socket() as sock:sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    created=False
    try:
        if not args.image:subprocess.run(['docker','build','-t',image,'.'],cwd=ROOT,check=True)
        run('docker','volume','create',volume);created=True
        run('docker','run','--rm','--user','0','--entrypoint','/bin/sh','-v',volume+':/data',image,'-c','chown 10001:10001 /data && chmod 700 /data')
        run('docker','run','-d','--name',name,'--user','10001:10001','--memory','128m','--cpus','0.5','--pids-limit','64','--read-only','--cap-drop=ALL','--security-opt=no-new-privileges','--tmpfs','/tmp:rw,nosuid,nodev,noexec,size=16m','-v',volume+':/data','-p',f'127.0.0.1:{port}:9001','-e','CONNECTOR_SERVICE_IDENTIFIER=hikvision-isecure','-e','CONNECTOR_INSTANCE_ID='+name,image)
        opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
        def health():
            with opener.open(f'http://127.0.0.1:{port}/health',timeout=2) as response:return response.status==200
        end=time.monotonic()+12
        while time.monotonic()<end:
            try:
                if health():break
            except OSError:pass
            time.sleep(.2)
        else:raise AssertionError('container health failed')
        state=json.loads(run('docker','inspect',name))[0]
        assert state['Config']['User']=='10001:10001' and state['HostConfig']['ReadonlyRootfs']
        assert state['HostConfig']['CapDrop']==['ALL']
        run('docker','exec',name,'/bin/sh','-c','test -s /licenses/LICENSE && test -s /licenses/dependencies/device-connector-sdk-go-Apache-2.0.txt')
        run('docker','exec',name,'/bin/sh','-c','test -w /data && test ! -w / && echo durable > /data/smoke-marker')
        run('docker','restart',name)
        time.sleep(.5)
        assert run('docker','exec',name,'cat','/data/smoke-marker')=='durable'
        inspect=json.loads(run('docker','image','inspect',image))[0]
        report={'passed':True,'scope':'isolated local container smoke; not ThingsPanel Agent installation','image_id':inspect['Id'],'local_image':image if args.keep_image else None,'architecture':inspect['Architecture'],'checks':['non-root 10001:10001','read-only root','cap-drop ALL','healthy HTTP','writable dedicated state volume','restart preserves state volume','dependency licenses in image']}
        (args.evidence or ROOT/'docs/acceptance-container.json').write_text(json.dumps(report,indent=2)+'\n')
        print(json.dumps(report,indent=2))
    finally:
        subprocess.run(['docker','rm','-f',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        if created:subprocess.run(['docker','volume','rm',volume],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        if not args.keep_image and not args.image:subprocess.run(['docker','image','rm',image],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
if __name__=='__main__':main()
