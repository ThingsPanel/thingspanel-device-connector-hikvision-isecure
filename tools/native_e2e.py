#!/usr/bin/env python3
"""Run isolated native fixture + ThingsPanel SDK process + real local MQTT broker.
This does not install a plugin in ThingsPanel or connect to a Hikvision server.
All subprocesses and test data belong exclusively to this run.
"""
import http.server, json, os, pathlib, shutil, socket, ssl, subprocess, tempfile, threading, time, urllib.request, urllib.parse
ROOT=pathlib.Path(__file__).resolve().parents[1]
OPENER=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def free_port():
    with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]
def request(base,path,body=None):
    req=urllib.request.Request(base+path,data=None if body is None else json.dumps(body).encode(),headers={'Content-Type':'application/json'})
    with OPENER.open(req,timeout=15) as resp:return resp.status,json.loads(resp.read() or b'{}')
def wait_until(fn,timeout=12):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        try:
            result=fn()
            if result:return result
        except (OSError,ValueError):pass
        time.sleep(.15)
    raise AssertionError('fixture readiness timeout')
def main():
    for cmd in ['go','openssl','mosquitto','mosquitto_sub','mosquitto_pub']:
        if not shutil.which(cmd):raise SystemExit(f'Required executable: {cmd}')
    processes=[];files=[];report={'scope':'native fixture + SDK + local MQTT, no real ThingsPanel installation or Hikvision upstream','checks':[]}
    def record(name):report['checks'].append(name);print('PASS',name,flush=True)
    with tempfile.TemporaryDirectory(prefix='hikvision-isecure-native-') as temp:
        d=pathlib.Path(temp);ports=[free_port() for _ in range(4)];plugin_port,upstream_port,mqtt_port,platform_port=ports
        for target,source in [('connector','.'),('upstream','./cmd/mock-service')]:subprocess.run(['go','build','-o',str(d/target),source],cwd=ROOT,check=True)
        cert,key=d/'cert.pem',d/'key.pem'
        subprocess.run(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-keyout',str(key),'-out',str(cert),'-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1,DNS:localhost'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,check=True)
        key.chmod(0o600)
        def spawn(name,args,env=None):
            f=(d/(name+'.log')).open('w');files.append(f);p=subprocess.Popen(args,env={**os.environ,**(env or {})},stdout=f,stderr=subprocess.STDOUT);processes.append(p);return p
        cfg={'base_url':f'https://127.0.0.1:{upstream_port}','isecure_version':'V1.5.100','app_key':'fixture-app','app_secret':'fixture-only-secret','event_types':'131329','event_receiver_key':'0123456789abcdef0123456789abcdef','event_receiver_origin':'https://callback.example.invalid'}
        binding={'id':'fixture-device','protocol_config':json.dumps({'camera_index_code':'camera-A'}),'voucher':json.dumps({'username':'fixture-device-token'})}
        snapshot=[{'voucher':json.dumps(cfg),'devices':[binding]}]
        class Platform(http.server.BaseHTTPRequestHandler):
            def log_message(self,*a):pass
            def do_POST(self):
                _=self.rfile.read(int(self.headers.get('Content-Length','0')))
                if self.headers.get('Authorization')!='Bearer managed-fixture':self.send_error(403);return
                data=snapshot if self.path=='/api/v1/plugin/service/access/list' else {}
                raw=json.dumps({'code':200,'data':data}).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(raw)
        server=http.server.ThreadingHTTPServer(('127.0.0.1',platform_port),Platform);thread=threading.Thread(target=server.serve_forever,daemon=True);thread.start()
        try:
            spawn('upstream',[str(d/'upstream')],{'MOCK_LISTEN_ADDR':f'127.0.0.1:{upstream_port}','MOCK_TLS_CERT_FILE':str(cert),'MOCK_TLS_KEY_FILE':str(key)})
            context=ssl.create_default_context(cafile=str(cert))
            def tls_ready():
                with socket.create_connection(('127.0.0.1',upstream_port),timeout=1) as raw:
                    with context.wrap_socket(raw,server_hostname='127.0.0.1'):return True
            wait_until(tls_ready)
            conf=d/'mosquitto.conf';conf.write_text(f'listener {mqtt_port} 127.0.0.1\nallow_anonymous true\npersistence false\n')
            spawn('broker',['mosquitto','-c',str(conf)])
            def broker_ready():
                with socket.create_connection(('127.0.0.1',mqtt_port),timeout=1):return True
            wait_until(broker_ready)
            spawn('subscriber',['mosquitto_sub','-h','127.0.0.1','-p',str(mqtt_port),'-t','devices/#','-q','1','-v'])
            env={'CONNECTOR_SERVICE_IDENTIFIER':'hikvision-isecure','CONNECTOR_INSTANCE_ID':'native-fixture-isecure','CONNECTOR_LISTEN_ADDR':f'127.0.0.1:{plugin_port}','THINGSPANEL_BACKEND_URL':f'http://127.0.0.1:{platform_port}','TP_PLUGIN_RUNTIME_TOKEN':'managed-fixture','TP_MQTT_BROKER':f'tcp://127.0.0.1:{mqtt_port}','ISCE_CA_FILE':str(cert),'ISCE_STATE_DIR':str(d/'state'),'SERVICE_SYNC_INTERVAL':'5s'}
            connector=spawn('connector',[str(d/'connector')],env);base=f'http://127.0.0.1:{plugin_port}'
            wait_until(lambda:request(base,'/health')[0]==200);record('SDK process health and managed binding startup')
            _,form=request(base,'/api/v1/form/config');assert 'app_secret' in form['schema']['properties'];record('tenant form contract')
            _,discovery=request(base,'/api/v1/plugin/device/list?'+urllib.parse.urlencode({'voucher':json.dumps(cfg),'page':1,'page_size':10}));assert discovery['data']['total']==1 and json.loads(discovery['data']['list'][0]['protocol_config'])['camera_index_code']=='camera-A';record('Artemis HTTPS authentication and camera discovery')
            def command(method,params):return request(base,'/api/v1/device/command',{'device_id':'fixture-device','command':{'method':method,'params':params}})[1]
            r=command('organizations',{'page':1,'page_size':10});assert json.loads(r['message'])['list'][0]['parentOrgIndexCode']=='root';record('organization hierarchy query')
            r=command('preview',{'protocol':'rtsp'});assert r['ok'] and json.loads(r['message'])['url'].startswith('rtsp://');record('on-demand preview response without fetching media')
            def event(status,event_id='fixture-event'):
                return {'method':'OnEventNotify','params':{'events':[{'eventId':event_id,'eventType':131329,'srcIndex':'camera-A','srcType':'camera','status':status,'happenTime':'2026-12-28T12:00:00+08:00'}]}}
            path='/isecure/events/'+cfg['event_receiver_key']
            wait_until(lambda:request(base,path,event(1))[0]==200)
            request(base,path,event(1));request(base,path,event(2));request(base,path,event(2))
            def messages():
                lines=(d/'subscriber.log').read_text().splitlines();out=[]
                for line in lines:
                    try:out.append(json.loads(line.split(' ',1)[1]))
                    except (ValueError,IndexError):pass
                return out
            wait_until(lambda:len([m for m in messages() if m.get('alarm_event_id')=='fixture-event'])==2)
            assert [m['alarm_status'] for m in messages() if m.get('alarm_event_id')=='fixture-event']==[1,2];record('real MQTT alarm delivery and duplicate/start-stop handling')
            subprocess.run(['mosquitto_pub','-h','127.0.0.1','-p',str(mqtt_port),'-t','devices/command/'+discovery['data']['list'][0]['device_number']+'/bridge-1','-q','1','-m',json.dumps({'method':'organizations','params':{'page':1,'page_size':10}})],check=True)
            ack=wait_until(lambda:next((m for m in messages() if m.get('result')==0 and m.get('method')=='organizations'),None))
            assert json.loads(ack['message'])['list'][0]['parentOrgIndexCode']=='root';record('device-scoped MQTT command and correlated response')
            wait_until(lambda:any(m.get('upstream_reachable') is True and m.get('camera_online_state')=='unknown' for m in messages()),timeout=38);record('real MQTT reachability telemetry stays distinct from camera online status')
            connector.terminate();connector.wait(timeout=8)
            connector=spawn('connector-restart',[str(d/'connector')],env);wait_until(lambda:request(base,'/health')[0]==200);wait_until(lambda:request(base,path,event(1))[0]==200)
            time.sleep(1.5);assert len([m for m in messages() if m.get('alarm_event_id')=='fixture-event'])==2;record('restart recovery and persisted duplicate suppression')
            snapshot[0]['devices']=[];request(base,'/api/v1/plugin/notification',{'event_type':'service_access.updated'})
            def unbound():
                try:command('online_status',{});return False
                except urllib.error.HTTPError as e:return e.code==500
            wait_until(unbound);request(base,path,event(1,'after-unbind'));time.sleep(1.5);assert not [m for m in messages() if m.get('alarm_event_id')=='after-unbind'];record('notification-driven unbind and no stale MQTT alarm delivery')
            report['passed']=True;report['limitations']=['Mock Artemis API, not vendor validation','Native executable, not container','Managed API fixture, not ThingsPanel installation','No authoritative camera online API evidence','No actual video playback']
        finally:
            server.shutdown();server.server_close()
            for p in reversed(processes):
                if p.poll() is None:
                    p.terminate()
                    try:p.wait(timeout=8)
                    except subprocess.TimeoutExpired:p.kill();p.wait()
            for f in files:f.close()
    out=ROOT/'docs/acceptance-native.json';out.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n');print('Evidence:',out)
if __name__=='__main__':main()
