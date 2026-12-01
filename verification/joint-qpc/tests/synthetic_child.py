"""Self-generated child; no window, media, account, network or external input."""
import json,os,select,sys,time
from pathlib import Path
mode=sys.argv[1];receipt=Path(os.environ['MYGO_READINESS_PATH']);raw=Path(os.environ['MYGO_NATURAL_PATH'])
def save(g):
 p=receipt.with_suffix('.tmp');p.write_text(json.dumps(g));p.replace(receipt)
def close():raw.write_text('{"synthetic":true,"Rows":[]}');raise SystemExit(0)
g={'Version':4,'Armed':True,'ArmValid':True,'ArmGeneration':1,'PlaybackStartedAt':1,'Ready':False}
if mode=='no-receipt':pass
elif mode=='preparing':save({'Version':4,'Armed':False,'Ready':False})
elif mode=='ready':g['Ready']=True;save(g)
elif mode=='exit-race':g['Ready']=True;save(g);close()
else:save(g)
while True:
 if mode!='ignore-close' and select.select([0],[],[],.02)[0]:
  c=os.read(0,64)
  if c==b'MYGO_PREFLIGHT_STOP_V1\n' or not c:close()
 else:time.sleep(.02)
