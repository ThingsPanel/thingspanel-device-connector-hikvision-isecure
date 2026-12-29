#!/usr/bin/env python3
"""Independent, synthetic Artemis wire fixture. No vendor SDK or connector imports."""
import base64,hashlib,hmac,http.server,json,pathlib,secrets,ssl,threading,time,urllib.request,urllib.parse
class ISCLab:
    def __init__(self,cert,key,port,media_root,plugin_origin,control_token):
        self.cert,self.key,self.port=cert,key,port
        self.media_root=pathlib.Path(media_root);self.plugin_origin=plugin_origin;self.control_token=control_token
        self.online='1';self.failure=None;self.subscription=None;self.nonces=set();self.tickets={};self.stats={'authenticated':0,'preview_requests':0,'online_requests':0,'callbacks':0}
        self.lock=threading.Lock()
        lab=self
        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self,*args):pass
            def reply(self,status,data):
                raw=json.dumps(data).encode();self.send_response(status);self.send_header('Content-Type','application/json');self.send_header('Cache-Control','no-store');self.end_headers();self.wfile.write(raw)
            def do_GET(self):
                path=urllib.parse.urlsplit(self.path).path
                parts=path.split('/')
                if len(parts)!=4 or parts[1]!='media':self.reply(404,{});return
                ticket,file=parts[2:]
                with lab.lock:expires=lab.tickets.get(ticket,0)
                if expires<time.monotonic():self.reply(403,{'error':'expired synthetic ticket'});return
                if file not in ['index.m3u8','segment00.ts','segment01.ts','segment02.ts']:self.reply(404,{});return
                p=lab.media_root/file
                if not p.exists():self.reply(404,{});return
                self.send_response(200);self.send_header('Content-Type','application/vnd.apple.mpegurl' if file.endswith('.m3u8') else 'video/mp2t');self.end_headers();self.wfile.write(p.read_bytes())
            def do_POST(self):
                size=int(self.headers.get('Content-Length','0'))
                if size>1048576:self.reply(413,{});return
                raw=self.rfile.read(size)
                try:body=json.loads(raw)
                except ValueError:self.reply(400,{});return
                if self.path.startswith('/isecure/events/'):
                    req=urllib.request.Request(lab.plugin_origin+self.path,data=raw,headers={'Content-Type':'application/json'})
                    try:
                        with urllib.request.urlopen(req,timeout=10) as response:self.reply(response.status,{})
                    except urllib.error.HTTPError as exc:self.reply(exc.code,{})
                    return
                if self.path=='/__fixture__/control':
                    if not hmac.compare_digest(self.headers.get('Authorization',''),'Bearer '+lab.control_token):self.reply(403,{});return
                    with lab.lock:
                        for field in ['online','failure']:
                            if field in body:setattr(lab,field,body[field])
                    if 'event' in body:
                        if not lab.subscription:self.reply(409,{'error':'not subscribed'});return
                        event=body['event'];dest=lab.subscription['eventDest'];ctx=ssl.create_default_context(cafile=str(lab.cert))
                        req=urllib.request.Request(dest,data=json.dumps({'method':'OnEventNotify','params':{'events':[event]}}).encode(),headers={'Content-Type':'application/json'})
                        with urllib.request.urlopen(req,context=ctx,timeout=10) as response:
                            if response.status!=200:self.reply(502,{});return
                        with lab.lock:lab.stats['callbacks']+=1
                    self.reply(200,{'stats':lab.stats,'subscription':bool(lab.subscription)});return
                # Authenticate the exact serialized body and normalized signed headers independently.
                names=self.headers.get('X-Ca-Signature-Headers','').split(',')
                if names!=['x-ca-key','x-ca-nonce','x-ca-timestamp']:self.reply(403,{'code':'401'});return
                digest=base64.b64encode(hashlib.md5(raw).digest()).decode()
                canonical='POST\n'+self.headers.get('Accept','')+'\n'+digest+'\n'+self.headers.get('Content-Type','')+'\n'
                canonical+=''.join(name+':'+self.headers.get(name,'').strip()+'\n' for name in names)+self.path
                signed=base64.b64encode(hmac.new(b'fixture-only-secret',canonical.encode(),hashlib.sha256).digest()).decode()
                nonce=self.headers.get('X-Ca-Nonce','')
                try:fresh=abs(time.time()*1000-int(self.headers.get('X-Ca-Timestamp','0')))<60000
                except ValueError:fresh=False
                with lab.lock:
                    valid=self.headers.get('X-Ca-Key')=='fixture-app' and self.headers.get('Content-MD5')==digest and hmac.compare_digest(signed,self.headers.get('X-Ca-Signature','')) and fresh and nonce not in lab.nonces
                    if valid:lab.nonces.add(nonce);lab.stats['authenticated']+=1
                if not valid:self.reply(403,{'code':'401','msg':'synthetic authorization rejected'});return
                if lab.failure:
                    self.reply(200,{'code':lab.failure,'msg':'synthetic error'});return
                data=None
                if self.path=='/artemis/api/resource/v1/cameras':
                    if not isinstance(body.get('pageNo'),int) or not isinstance(body.get('pageSize'),int):self.reply(400,{});return
                    data={'total':1,'pageNo':1,'pageSize':body['pageSize'],'list':[{'cameraIndexCode':'lab-channel-201','cameraName':'Synthetic camera 201','regionIndexCode':'lab-region-1','encodeDevIndexCode':'lab-encoder-1','status':None}]}
                elif self.path=='/artemis/api/resource/v1/org/orgList':data={'total':1,'pageNo':1,'list':[{'orgIndexCode':'lab-org-1','orgName':'Synthetic organization','parentOrgIndexCode':'root','orgPath':'Root/Synthetic'}]}
                elif self.path=='/artemis/api/nms/v1/online/camera/get':
                    if body.get('indexCodes')!=['lab-channel-201'] or body.get('pageNo')!=1:self.reply(400,{});return
                    lab.stats['online_requests']+=1;data={'list':[{'indexCode':'lab-channel-201','online':lab.online}]}
                elif self.path=='/artemis/api/video/v2/cameras/previewURLs':
                    if body.get('cameraIndexCode')!='lab-channel-201' or body.get('protocol')!='hls':self.reply(400,{});return
                    ticket=secrets.token_hex(16);lab.tickets[ticket]=time.monotonic()+6;lab.stats['preview_requests']+=1
                    data={'url':f'https://127.0.0.1:{lab.port}/media/{ticket}/index.m3u8'}
                elif self.path=='/artemis/api/eventService/v1/eventSubscriptionByEventTypes':
                    if body.get('eventTypes')!=[131329] or body.get('subType')!=0:self.reply(400,{});return
                    lab.subscription={'eventTypes':body['eventTypes'],'eventDest':body['eventDest']}
                elif self.path=='/artemis/api/eventService/v1/eventSubscriptionView':data={'detail':[] if lab.subscription is None else [lab.subscription]}
                else:self.reply(404,{});return
                self.reply(200,{'code':'0','msg':'success','data':data})
        self.server=http.server.ThreadingHTTPServer(('0.0.0.0',port),Handler)
        ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);ctx.load_cert_chain(str(cert),str(key));self.server.socket=ctx.wrap_socket(self.server.socket,server_side=True)
    def start(self):threading.Thread(target=self.server.serve_forever,daemon=True).start()
    def close(self):self.server.shutdown();self.server.server_close()
