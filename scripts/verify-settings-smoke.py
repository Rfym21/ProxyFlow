#!/usr/bin/env python3
"""Run an isolated process to verify settings, authentication, rollback and two real restarts."""
import json
import os
from pathlib import Path
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request
import urllib.error

binary = str(Path(sys.argv[1]).resolve())
def port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]
with tempfile.TemporaryDirectory(prefix='proxyflow-settings-') as directory:
    root=Path(directory);db=root/'pool.db';api_port,proxy_port=port(),port();new_api,new_proxy=port(),port()
    cfg={'proxyPort':str(proxy_port),'apiPort':str(api_port),'apiKey':'settings-initial-key','authUsername':'entry-user','authPassword':'entry-credential','checkURL':'http://check.local/','checkRetry':1}
    initial=root/'initial.json';initial.write_text(json.dumps(cfg));env=dict(os.environ,PROXY_DB=str(db),API_KEY='ignored',API_PORT='1',PROXY_PORT='1',API_ENABLED='false',AUTH_USERNAME='ignored',ACCESS_LOG='garbage',PROXY_URLS='http://never-fetch.invalid')
    subprocess.run([binary,'init','--settings',str(initial)],env=env,cwd=root,check=True,capture_output=True)
    process=None;base='';key=cfg['apiKey'];log=(root/'server.log').open('w+')
    opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
    def request(path,body=None,expected=200,token=None,method=None):
        payload=json.dumps(body).encode() if body is not None else None
        req=urllib.request.Request(base+path,data=payload,method=method,headers={'X-API-Key':key if token is None else token,'Content-Type':'application/json'})
        try:res=opener.open(req,timeout=5)
        except urllib.error.HTTPError as error:res=error
        with res:
            raw=res.read();assert res.status==expected,(res.status,raw);return json.loads(raw)
    def start(api):
        global process,base
        base='http://127.0.0.1:'+str(api);process=subprocess.Popen([binary],env=env,cwd=root,stdout=log,stderr=log)
        deadline=time.monotonic()+10
        while time.monotonic()<deadline:
            assert process.poll() is None,'unexpected exit'
            try:request('/api/status');return
            except (OSError,TimeoutError):time.sleep(.02)
        raise AssertionError('start timeout')
    def stop():
        if process and process.poll() is None:process.send_signal(signal.SIGTERM);assert process.wait(timeout=10)==0
    def entry_auth_check(proxy):
        connection=socket.create_connection(('127.0.0.1',proxy),timeout=2)
        connection.sendall(b'GET http://check.local/ HTTP/1.1\r\nHost: check.local\r\n\r\n');reply=connection.recv(1024);connection.close();assert b'407' in reply,reply
    try:
        start(api_port);entry_auth_check(proxy_port)
        first=request('/api/settings')['data'];assert not first['restartRequired'];assert 'apiKey' not in first['settings'] and 'authPassword' not in first['settings']
        request('/api/settings',token='',expected=401)
        for invalid_key in ['fixture'+chr(0)+'blocked', 'fixture'+chr(9)+'blocked',
                            'fixture'+chr(127)+'blocked', '管理密钥']:
            request('/api/settings', {'revision':first['revision'], 'settings':{'accessLog':False},
                                     'newAPIKey':invalid_key}, method='PUT', expected=400)
            unchanged=request('/api/settings')['data']
            assert unchanged['revision']==first['revision'] and unchanged['settings']==first['settings']
        body={'revision':first['revision'],'settings':{'proxyPort':str(new_proxy),'apiPort':str(new_api),'maxIdleConns':0,'maxIdleConnsPerHost':0,'accessLog':False,'proxyURLs':[],'proxyURLIntervalSeconds':0,'authUsername':''},'newAuthPassword':'','newAPIKey':'settings-rotated-key'}
        with sqlite3.connect(db) as fault:fault.execute("CREATE TRIGGER fail_settings BEFORE UPDATE ON app_settings BEGIN SELECT RAISE(ABORT,'synthetic'); END")
        request('/api/settings',body,method='PUT',expected=500);assert request('/api/settings')['data']['revision']==first['revision'];entry_auth_check(proxy_port)
        with sqlite3.connect(db) as fault:fault.execute('DROP TRIGGER fail_settings')
        saved=request('/api/settings',body,method='PUT')['data'];assert saved['restartRequired'];request('/api/settings',expected=401,token=key)
        key='settings-rotated-key';assert request('/api/settings')['data']['settings']['maxIdleConns']==0;entry_auth_check(proxy_port)
        stop()
        # Completely remove old process configuration; then deliberately put it
        # back with conflicts for the second restart. Both must use SQLite.
        original_env=env.copy();env={'PATH':os.environ['PATH'],'PROXY_DB':str(db)}
        for i in range(2):
            start(new_api);settings=request('/api/settings')['data'];assert not settings['restartRequired'];s=settings['settings'];assert s['proxyPort']==str(new_proxy) and s['apiPort']==str(new_api) and s['accessLog'] is False and s['maxIdleConns']==0 and s['proxyURLs']==[] and s['authUsername']=='' and s['proxyURLIntervalSeconds']==0
            request('/api/settings',token='settings-initial-key',expected=401);subprocess.run([binary,'healthcheck'],env=env,cwd=root,check=True,capture_output=True)
            stop();env=original_env
        recovery=root/'recovery.json';recovery.write_text(json.dumps({'apiEnabled':False}))
        subprocess.run([binary,'configure','--settings',str(recovery)],env=env,cwd=root,check=True,capture_output=True)
        process=subprocess.Popen([binary],env=env,cwd=root,stdout=log,stderr=log)
        deadline=time.monotonic()+5
        while True:
            try:connection=socket.create_connection(('127.0.0.1',new_proxy),timeout=.2);connection.close();break
            except OSError:
                assert time.monotonic()<deadline;time.sleep(.02)
        with sqlite3.connect(db) as saved_db:assert json.loads(saved_db.execute('SELECT json FROM app_settings').fetchone()[0])['apiEnabled'] is False
        subprocess.run([binary,'healthcheck'],env=env,cwd=root,check=True,capture_output=True)
        try:socket.create_connection(('127.0.0.1',new_api),timeout=.2)
        except OSError:pass
        else:raise AssertionError('disabled API still listening')
        stop();recovery.write_text(json.dumps({'apiEnabled':True}))
        subprocess.run([binary,'configure','--settings',str(recovery)],env=env,cwd=root,check=True,capture_output=True);start(new_api);assert not request('/api/settings')['data']['restartRequired'];stop()
        print(json.dumps({'result':'PASS','checks':['initialization','only PROXY_DB','authenticated redacted settings','invalid header keys atomically rejected','HTTP proxy authentication','transaction rollback','key rotation','old token 401','pending restart','two real restarts','false/zero/empty persistence','DB healthcheck','disabled API false persists','offline recovery']}))
    finally:stop();log.close()
