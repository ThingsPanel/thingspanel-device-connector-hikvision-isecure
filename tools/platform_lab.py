#!/usr/bin/env python3
"""Actual local ThingsPanel API + native plugin + independent synthetic Artemis/video.
Never edits a shared Agent catalog, copies a license, or uses an existing tenant's devices.
"""
import argparse,json,os,pathlib,secrets,socket,ssl,subprocess,time,urllib.request,urllib.parse,urllib.error
from isc_lab_server import ISCLab
ROOT=pathlib.Path(__file__).resolve().parents[1]
OPENER=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def free_port():
    with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]
def private_write(path,obj):
    path.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
    fd=os.open(path,os.O_CREAT|os.O_TRUNC|os.O_WRONLY,0o600)
    with os.fdopen(fd,'w') as out:out.write(json.dumps(obj,indent=2) if not isinstance(obj,str) else obj)
def wait(fn,seconds=40):
    end=time.monotonic()+seconds;last=None
    while time.monotonic()<end:
        try:
            result=fn()
            if result:return result
        except Exception as exc:last=type(exc).__name__
        time.sleep(.5)
    raise RuntimeError('condition timeout: '+str(last))
def main():
    p=argparse.ArgumentParser();p.add_argument('--base-url',required=True);p.add_argument('--admin-account-file',type=pathlib.Path,required=True);p.add_argument('--account-file',type=pathlib.Path,required=True);p.add_argument('--state-dir',type=pathlib.Path,required=True);p.add_argument('--evidence-dir',type=pathlib.Path,required=True);p.add_argument('--mqtt-broker',default='tcp://127.0.0.1:58148');args=p.parse_args()
    if urllib.parse.urlsplit(args.base_url).hostname not in ['127.0.0.1','localhost']:raise SystemExit('local acceptance API only')
    args.state_dir.mkdir(mode=0o700,parents=True,exist_ok=True);args.evidence_dir.mkdir(parents=True,exist_ok=True)
    statefile=args.state_dir/'platform-state.json';state=json.loads(statefile.read_text()) if statefile.exists() else {}
    report={'scope':'actual ThingsPanel API/telemetry with synthetic Artemis, virtual silent video and native plugin; no vendor hardware or signed Agent installation','checks':[]}
    def record(name):report['checks'].append(name);print('PASS',name,flush=True)
    def persist():private_write(statefile,state)
    def api(method,path,token=None,body=None,query=None):
        url=args.base_url+path+('?' +urllib.parse.urlencode(query) if query else '')
        req=urllib.request.Request(url,method=method,data=None if body is None else json.dumps(body).encode(),headers={'Content-Type':'application/json',**({'x-token':token} if token else {})})
        try:
            with OPENER.open(req,timeout=25) as r:obj=json.load(r)
        except urllib.error.HTTPError as exc:raise RuntimeError(f'local API {path}: HTTP {exc.code}') from None
        if obj.get('code') not in [0,200,'0','200']:raise RuntimeError(f'local API {path}: code {obj.get("code")}')
        return obj.get('data')
    admin_credentials=json.loads(args.admin_account_file.read_text());admin_credentials=admin_credentials.get('admin',admin_credentials)
    admin=api('POST','/api/v1/login',body=admin_credentials)['token']
    if args.account_file.exists():creds=json.loads(args.account_file.read_text())
    else:
        creds={'email':'hikvision-isecure-'+secrets.token_hex(4)+'@example.invalid','password':'Aa9!'+secrets.token_hex(12)};private_write(args.account_file,creds)
        api('POST','/api/v1/user',admin,{**creds,'name':'Hikvision iSecure isolated acceptance','phone_number':'2025550198','remark':'Synthetic upstream only; dedicated connector tenant'})
    tenant=api('POST','/api/v1/login',body=creds)['token'];record('dedicated ThingsPanel tenant login')
    plugin_port,tls_port=free_port(),free_port();plugin_origin=f'http://127.0.0.1:{plugin_port}'
    service_config=json.dumps({'http_address':f'host.docker.internal:{plugin_port}','sub_topic_prefix':'plugin/hikvision-isecure/'})
    services=api('GET','/api/v1/service/list',admin,query={'page':1,'page_size':100})['list']
    matches=[s for s in services if s.get('service_identifier')=='hikvision-isecure']
    if matches:
        if state.get('service_id')!=matches[0]['id']:raise RuntimeError('service identifier exists outside this run state; refusing overwrite')
        api('PUT','/api/v1/service',admin,{'id':state['service_id'],'name':'Hikvision iSecure simulated acceptance','service_identifier':'hikvision-isecure','service_type':2,'version':'0.1.0','description':'Synthetic upstream integration','service_config':service_config,'remark':'Dedicated local connector acceptance'})
    else:
        row=api('POST','/api/v1/service',admin,{'name':'Hikvision iSecure simulated acceptance','service_identifier':'hikvision-isecure','service_type':2,'version':'0.1.0','description':'Synthetic upstream integration','service_config':service_config,'remark':'Dedicated local connector acceptance'});state['service_id']=row['id'];persist()
    instance='hikvision-isecure-lab-'+secrets.token_hex(6)
    identity=api('POST','/api/v1/plugin/runtime/identity',tenant,{'plugin_instance':instance,'service_identifier':'hikvision-isecure','generation':1,'ttl_hours':2})
    tokenfile=args.state_dir/'runtime-token';private_write(tokenfile,identity['token']);record('official tenant-scoped runtime identity issuance')
    cert,key=args.state_dir/'ca.pem',args.state_dir/'key.pem'
    if not cert.exists():
        subprocess.run(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-keyout',str(key),'-out',str(cert),'-days','2','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1,DNS:localhost,DNS:host.docker.internal'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,check=True);key.chmod(0o600)
    media=args.evidence_dir/'synthetic-video';media.mkdir(exist_ok=True)
    subprocess.run(['ffmpeg','-nostdin','-hide_banner','-loglevel','error','-y','-f','lavfi','-i','testsrc2=size=320x180:rate=10','-t','3','-an','-c:v','libx264','-threads','1','-pix_fmt','yuv420p','-g','10','-hls_time','1','-hls_playlist_type','vod','-hls_segment_filename',str(media/'segment%02d.ts'),str(media/'index.m3u8')],check=True)
    control=secrets.token_hex(24);lab=ISCLab(cert,key,tls_port,media,plugin_origin,control);lab.start()
    cfg={'base_url':f'https://127.0.0.1:{tls_port}','isecure_version':'V1.5.100','app_key':'fixture-app','app_secret':'fixture-only-secret','online_profile':'community-nms-v1','event_types':'131329','event_receiver_key':'0123456789abcdef0123456789abcdef','event_receiver_origin':f'https://127.0.0.1:{tls_port}'}
    voucher=json.dumps(cfg,separators=(',',':'))
    env={**os.environ,'CONNECTOR_SERVICE_IDENTIFIER':'hikvision-isecure','CONNECTOR_INSTANCE_ID':instance,'CONNECTOR_LISTEN_ADDR':f'127.0.0.1:{plugin_port}','THINGSPANEL_BACKEND_URL':args.base_url,'TP_PLUGIN_RUNTIME_TOKEN_FILE':str(tokenfile),'TP_MQTT_BROKER':args.mqtt_broker,'ISCE_CA_FILE':str(cert),'ISCE_STATE_DIR':str(args.state_dir/'event-state'),'SERVICE_SYNC_INTERVAL':'5s','ISCE_POLL_INTERVAL':'5s','GOMAXPROCS':'2'}
    binary=args.evidence_dir/'connector';subprocess.run(['go','build','-p','2','-o',str(binary),'.'],cwd=ROOT,check=True)
    logfile=(args.evidence_dir/'connector.log').open('w');proc=subprocess.Popen([str(binary)],env=env,stdout=logfile,stderr=subprocess.STDOUT)
    context=ssl.create_default_context(cafile=str(cert))
    def control_call(body):
        req=urllib.request.Request(f'https://127.0.0.1:{tls_port}/__fixture__/control',data=json.dumps(body).encode(),headers={'Content-Type':'application/json','Authorization':'Bearer '+control})
        with urllib.request.urlopen(req,context=context,timeout=15) as r:return json.load(r)
    def sdk_command(method,params=None):
        req=urllib.request.Request(plugin_origin+'/api/v1/device/command',data=json.dumps({'device_id':state['device_id'],'command':{'method':method,'params':params or {}}}).encode(),headers={'Content-Type':'application/json'})
        with OPENER.open(req,timeout=15) as r:result=json.load(r)
        assert result['ok'];return json.loads(result['message'])
    try:
        wait(lambda:OPENER.open(plugin_origin+'/health',timeout=2).status==200)
        form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':state['service_id']});assert 'online_profile' in json.dumps(form);record('actual ThingsPanel service registry and tenant form')
        if state.get('access_id'):
            api('PUT','/api/v1/service/access',tenant,{'id':state['access_id'],'voucher':voucher})
        else:
            row=api('POST','/api/v1/service/access',tenant,{'name':'hikvision-isecure-synthetic-access','service_plugin_id':state['service_id'],'voucher':voucher,'operation_key':'isc-'+secrets.token_hex(10)});state['access_id']=row['id'];persist()
        def discover():return api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
        found=discover();assert found['total']==1;device=found['list'][0];assert json.loads(device['protocol_config'])['camera_index_code']=='lab-channel-201';record('actual platform-to-plugin camera discovery and signed Artemis request')
        if not device.get('is_bind') and not state.get('device_id'):
            api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':state['access_id'],'device_list':[{'device_name':'Hikvision synthetic camera 201','device_number':device['device_number'],'protocol_config':device['protocol_config']}]})
        rows=api('GET','/api/v1/device',tenant,query={'service_access_id':state['access_id'],'page':1,'page_size':100})['list'];assert len(rows)==1;state['device_id']=rows[0]['id'];persist()
        wait(lambda:discover()['list'][0].get('is_bind'));record('actual platform device bind and discovery readback')
        def metrics():return {x['key']:x['value'] for x in (api('GET','/api/v1/telemetry/datas/current/'+state['device_id'],tenant) or [])}
        wait(lambda:metrics().get('camera_online_state')=='online',seconds=70);record('real platform MQTT telemetry readback: remote camera online')
        control_call({'online':'0'});wait(lambda:metrics().get('camera_online_state')=='offline');record('real platform MQTT telemetry readback: remote camera offline')
        control_call({'online':'unrecognized'});wait(lambda:metrics().get('camera_online_state')=='unknown');record('unknown upstream state never guessed offline')
        control_call({'online':'1'});wait(lambda:metrics().get('camera_online_state')=='online')
        org=wait(lambda:sdk_command('organizations',{'page':1,'page_size':10}));assert org['list'][0]['orgIndexCode']=='lab-org-1';record('organization hierarchy through real plugin client')
        preview=sdk_command('preview',{'protocol':'hls','stream_type':0});url=preview['url']
        def play(target):
            return subprocess.run(['ffmpeg','-nostdin','-hide_banner','-loglevel','error','-tls_verify','1','-ca_file',str(cert),'-i',target,'-t','1','-an','-f','null','-'],capture_output=True,timeout=15)
        result=play(url);assert result.returncode==0,'synthetic video decode failed';record('preview URL delivers and decodes silent synthetic H264 HLS video')
        time.sleep(6.1);assert play(url).returncode!=0;fresh=sdk_command('preview',{'protocol':'hls'});assert fresh['url']!=url and play(fresh['url']).returncode==0;record('expired preview rejected, new on-demand URL reconnects and decodes')
        wait(lambda:control_call({})['subscription'])
        event={'eventId':'synthetic-event-201','eventType':131329,'srcIndex':'lab-channel-201','srcType':'camera','status':1,'happenTime':'2026-12-29T12:00:00+08:00'}
        for status in [1,1,2,2]:event['status']=status;control_call({'event':event.copy()})
        wait(lambda:str(metrics().get('alarm_status'))=='2');record('actual platform alarm start/stop metadata readback')
        disk=json.loads((args.state_dir/'event-state/events.json').read_text());assert len(disk)==2;record('four callback deliveries persist exactly two unique event-state records')
        control_call({'failure':'429'});wait(lambda:str(metrics().get('upstream_reachable')).lower()=='false');assert metrics().get('camera_online_state')=='unknown';record('upstream error becomes unreachable and unknown without fabricated status')
        control_call({'failure':None});wait(lambda:str(metrics().get('upstream_reachable')).lower()=='true')
        api('DELETE','/api/v1/device/'+state['device_id'],tenant);state.pop('device_id');persist();wait(lambda:not discover()['list'][0].get('is_bind'));record('actual platform unbind and discovery readback')
        report.update(passed=True,platform_version='local v1.4.10 backend image',agent_install=False,real_upstream=False,virtual_video='H264 HLS generated locally without audio',fixture_ticket_ttl_seconds=6,checks_count=len(report['checks']))
    finally:
        proc.terminate()
        try:proc.wait(timeout=10)
        except subprocess.TimeoutExpired:proc.kill();proc.wait()
        logfile.close();lab.close()
        api('POST','/api/v1/plugin/runtime/identity/revoke',tenant,{'plugin_instance':instance})
        (args.evidence_dir/'acceptance-platform.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    (ROOT/'docs/acceptance-platform.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
if __name__=='__main__':main()
