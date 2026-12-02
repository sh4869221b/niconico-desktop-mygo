"""Join delayed DXGI snapshots to stock submit boundaries, then partition wall and UI CPU."""
from collections import Counter
import math

PHASES = "outside get_message dispatch player other_window ready mf_other mf_tick mf_write_key mf_transfer mf_write_release renderer_other render_build render_issue gpu_read_key gpu_read_release present comment_panel comment_rows danmaku observer".split()
COUNTERS = "frame_calls fresh_ticks published write_key_failed transfer_failed read_key_failed comment_scroll panel_calls row_builds overlay_calls host_arrivals overlay_labels_built".split()
START, END = 138_000_000, 240_000_000
QUANTUM_US = 16_000  # sensitivity allowance, not a calibrated error bound
EXPECTED = (7,640,480,1044,661)  # danmaku/list/follow all on, video and client sizes
def check(ok, reason):
    if not ok:
        raise ValueError(reason)

def dist(values):
    if not values:
        return {"n":0}
    a=sorted(values)
    return {"n":len(a), "p50":a[math.ceil(len(a)*.50)-1], "p99":a[math.ceil(len(a)*.99)-1], "max":a[-1]}

def deltas(a,b,field,names):
    v=[y-x for x,y in zip(a[field],b[field],strict=True)]
    check(len(v)==len(names) and min(v)>=0,"cumulative "+field+" went backward")
    return dict(zip(names,v))

def interval(old,new,gap,mode):
    wall=(new["At"]-old["At"])/1000
    check(wall>0,"invalid submission interval")
    phases=deltas(old,new,"Phases",PHASES)
    counts=deltas(old,new,"Counts",COUNTERS)
    for field,evt in (("Published","published"),("OverlayPasses","overlay_calls"),("OverlayLabels","overlay_labels_built")):
        check(0<=old["Draw"][field]<=new["Draw"][field]<=new["Counts"][COUNTERS.index(evt)],"draw activity counts inconsistent with submit")
    if mode=="phases":
        check(sum(phases.values())==new["At"]-old["At"],"exclusive wall budget does not close")
    else:
        check(not any(phases.values()) and not any(counts.values()),"deep capture leaked into reference")
    us={k:v/1000 for k,v in phases.items() if v}
    k=(new["Kernel"]-old["Kernel"])/10
    u=(new["User"]-old["User"])/10
    width=(new["AfterCPU"]-new["At"]+old["AfterCPU"]-old["At"])/1000
    margin=QUANTUM_US+width
    ok=(old["PumpThread"] and new["PumpThread"] and min(old["Kernel"],old["User"],new["Kernel"],new["User"],k,u)>=0
        and k+u<=wall+margin)
    charged=max(0,min(wall,k+u-margin)) if ok else None
    uncharged=max(0,wall-(k+u+margin)) if ok else None
    criterion=max(50_000,max(wall,gap)/2)
    dominant=[]
    for phase,p in us.items():
        if p<criterion:
            continue
        cpu=max(0,charged-(wall-p)) if ok else None
        low=max(0,uncharged-(wall-p)) if ok else None
        state="charged" if ok and cpu>=criterion else "low_ui_cpu" if ok and low>=criterion else "mixed_or_unresolved"
        dominant.append({"phase":phase,"wall_us":p,"state":state,"charged_evidence_us":cpu,"low_cpu_evidence_us":low})
    return {"ids":[old["Stats"]["ID"],new["Stats"]["ID"]],"submit_seq":[old["Seq"],new["Seq"]],
            "media_us":[old["Draw"]["MediaUS"],new["Draw"]["MediaUS"]],"display_us":gap,"submit_us":wall,
            "draw_gap_us":(new["Draw"]["At"]-old["Draw"]["At"])/1000,
            "clock_age_at_draw_us":(new["Draw"]["At"]-new["Draw"]["ClockAt"])/1000,
            "cpu_ok":ok,"kernel_us":k if ok else None,"user_us":u if ok else None,
            "charged_evidence_us":charged,"low_cpu_evidence_us":uncharged,"margin_us":margin,
            "phase_us":us,"counts":counts if mode=="phases" else None,
            "last_transferred_pts_100ns":[old["PTS"],new["PTS"]] if mode=="phases" else None,
            "draw_transfer_pts_100ns":[old["Draw"]["TransferPTS"],new["Draw"]["TransferPTS"]] if mode=="phases" else None,
            "draw_published_delta":new["Draw"]["Published"]-old["Draw"]["Published"] if mode=="phases" else None,
            "draw_overlay_passes":new["Draw"]["OverlayPasses"]-old["Draw"]["OverlayPasses"] if mode=="phases" else None,
            "draw_labels_built":new["Draw"]["OverlayLabels"]-old["Draw"]["OverlayLabels"] if mode=="phases" else None,
            "observer_query_us_at_prior_submit":(old["AfterQuery"]-old["AfterCPU"])/1000,
            "dominant":dominant,"producer_under_half_display":wall<gap/2}

def settings(draw):
    return tuple(draw[k] for k in ("Flags","VideoW","VideoH","W","H"))

def analyze(doc,expected_mode=None,*,expected=EXPECTED):
    mode=doc["Mode"]
    check(doc["Format"]==1 and mode in ("reference","phases") and (not expected_mode or mode==expected_mode),"capture schema or mode")
    rows=doc["Rows"]
    check(doc["Total"]==len(rows) and doc["Dropped"]==0 and not doc["Invalid"],"record loss or observer partition failure")
    check(doc["Phases"]==PHASES and doc["Counters"]==COUNTERS,"unexpected phase names")
    check(doc["GPUDropped"]==0,"loss of GPU result records")
    gpu={}
    for g in doc["GPU"] or []:
        key=tuple(g[k] for k in ("Epoch","Host","Chain","Frame"))
        check(mode=="phases" and min(key)>0 and g["Ticks"]>=0 and g["Frequency"]>0 and g["ReturnedAt"]>0,"invalid stock GPU query observation")
        gpu[key]=g if key not in gpu else None
    def gpu_draw(r):
        g=gpu.get(tuple(r[k] for k in ("Epoch","Host","Chain","Frame")))
        if g is None or g["ReturnedAt"]<r["Draw"]["At"]:return None
        return g["Ticks"]*1_000_000/g["Frequency"]
    mapped={}
    prev=None
    prior_id=None
    generation=None
    reasons=Counter()
    measures=[]
    core_rows=[]
    last=None
    core_epochs=set()
    all_settings=set()
    def reset():
        nonlocal prev,prior_id
        mapped.clear()
        prev=prior_id=None

    for idx,r in enumerate(rows):
        check(r["Seq"]==idx and 0<=r["At"]<=r["AfterCPU"]<=r["AfterQuery"],"trace sequence or counter bracket")
        check(last is None or last["AfterQuery"]<=r["At"],"overlapping submission anchors")
        check(len(r["Phases"])==len(PHASES) and len(r["Counts"])==len(COUNTERS),"row shape")
        if last is not None and last["Epoch"]==r["Epoch"]:
            # Check the budget even for a row whose DXGI snapshot is unusable.
            w=deltas(last,r,"Phases",PHASES)
            check(sum(w.values())==(r["At"]-last["At"] if mode=="phases" else 0),"broken partition between observed calls")
            steps=deltas(last,r,"Counts",COUNTERS)
            if mode=="reference":
                check(not any(steps.values()),"nonzero reference counters")
        last=r
        d=r["Draw"]
        core=START<=d["MediaUS"]<=END
        if core:
            core_epochs.add((r["Epoch"],r["Host"],r["Chain"]))
            all_settings.add(settings(d))
            core_rows.append(r)
        gen=(r["Epoch"],r["Host"],r["Chain"])
        if generation!=gen:
            reset()
            generation=gen
        if not r["Eligible"]:
            if core:reasons["ineligible_present"]+=1
            reset()
            continue
        check(r["PresentHR"]==0 and 0<r["Host"]==d["Host"] and r["Epoch"]==d["Epoch"] and d["Source"]>0 and
              r["Frame"]==d["Frame"] and 0<d["ClockAt"]<=d["At"]<=r["At"],"draw and submit association")
        s=r["Stats"]
        if s["IDHR"]!=0 or s["StatsHR"]!=0 or s["Hz"]<=0:
            if core:reasons[f"query_hr_{s['IDHR']}_{s['StatsHR']}"]+=1
            reset()
            continue
        sub,shown=s["ID"],s["Shown"]
        if prior_id is not None and sub!=prior_id+1:
            if core:reasons["submission_id_jump"]+=1
            reset()
        prior_id=sub
        mapped[sub]=r
        current=mapped.get(shown)
        if not current:
            if core:reasons["no_matching_submission"]+=1
            prev=None
            continue
        exact=s["QPC"] if s["SyncRefresh"]==s["Refresh"] and s["QPC"]>0 else None
        if prev and shown==prev[0] and s["Refresh"]==prev[1]:
            if core:reasons["repeated_snapshot"]+=1
            if prev[2] is None and exact:
                prev=(shown,s["Refresh"],exact,s["Hz"],current)
            continue
        if prev and (shown<=prev[0] or s["Refresh"]<=prev[1]):
            if core:reasons["regressed_or_retimed_display_snapshot"]+=1
            reset()
            continue
        if prev:
            oid,refresh,t,hz,old=prev
            both=all(START<=x["Draw"]["MediaUS"]<=END for x in (old,current))
            if both:
                contiguous=(shown==oid+1 and s["Refresh"]>refresh and old["Seq"]+1==current["Seq"] and
                            old["Frame"]<current["Frame"] and old["Draw"]["At"]<current["Draw"]["At"] and
                            old["Draw"]["Source"]==current["Draw"]["Source"] and
                            old["Draw"]["MediaUS"]<=current["Draw"]["MediaUS"])
                if contiguous and t and exact and hz==s["Hz"] and exact>t:
                    gap=exact*1_000_000//hz-t*1_000_000//hz
                    measures.append(interval(old,current,gap,mode))
                    measures[-1]["refresh_period_us"]=gap/(s["Refresh"]-refresh)
                    measures[-1]["stock_gpu_draw_us"]=[gpu_draw(old),gpu_draw(current)]
                else:
                    reasons["display_discontinuity_or_unmatched_refresh"]+=1
        prev=(shown,s["Refresh"],exact,s["Hz"],current)
    if not measures:
        return {"mode":mode,"valid":False,"problems":["no exact, consecutive DXGI pairs in the study interval"],
                "pairs":0,"long_count":None,"exclusions":dict(reasons),"trace_rows":len(rows)}
    by_id={(m["submit_seq"][0],m["submit_seq"][1]):m for m in measures}
    check(len(by_id)==len(measures),"the same mapped presentation pair occurred twice")
    long=[]
    for m in measures:
        if m["display_us"]>=100_000:
            def neighbor(key):
                n=by_id.get(key)
                if n is None or n["display_us"]>50_000:
                    return None
                return {k:n[k] for k in ("ids","media_us","display_us","submit_us","cpu_ok","phase_us","stock_gpu_draw_us")}
            a,b=m["submit_seq"]
            m["before"]=neighbor((a-1,a))
            m["after"]=neighbor((b,b+1))
            long.append(m)
    span=[min(r["Draw"]["MediaUS"] for r in core_rows),max(r["Draw"]["MediaUS"] for r in core_rows)]
    exposure=sum(m["display_us"] for m in measures)
    sampled_span=(core_rows[-1]["At"]-core_rows[0]["At"])/1000
    check(sampled_span>0,"zero application-clock exposure")
    blocks=[0]*10
    for m in measures:
        blocks[min(9,(m["media_us"][0]-START)*10//(END-START))]+=1
    problems=[]
    if len(core_epochs)!=1:problems.append("multiple sessions, swap-chain generations or settings transitions")
    if all_settings!={expected}:problems.append("overlay/list/follow flags or video/client size differ from protocol")
    if span[0]-START>750_000 or END-span[1]>750_000:problems.append("missing study endpoints")
    if len(measures)<1000 or min(blocks)<25 or not .80<=exposure/sampled_span<=1.05:problems.append("insufficient or inconsistent exact DXGI exposure")
    if any(not r["PumpThread"] for r in core_rows):problems.append("submission on unverified UI thread")
    totals=deltas(core_rows[0],core_rows[-1],"Counts",COUNTERS) if len(core_epochs)==1 else {}
    if mode=="phases" and totals and any(totals[k]==0 for k in (("frame_calls","published","panel_calls","host_arrivals") + (("overlay_calls",) if expected[0]&1 else ()))):
        problems.append("native-frame or comment observation sites missing in the study window")
    if long and sum(m["cpu_ok"] for m in long)<.8*len(long):
        problems.append("less than 80 percent of long intervals have usable UI CPU anchors")
    # Retain measured gaps even when a comparison is ineligible. A run with no
    # eligible pairs above takes a different branch from a matched zero-gap run.
    return {"mode":mode,"valid":not problems,"problems":problems,"trace_rows":len(rows),"core_media_us":span,
            "settings_seen":[list(v) for v in sorted(all_settings)],"pairs":len(measures),"pairs_per_tenth":blocks,
            "exact_display_exposure_us":exposure,"exposure_fraction":exposure/sampled_span,"application_span_us":sampled_span,
            "effective_media_seconds_per_wall_second":(span[1]-span[0])/sampled_span,
            "refresh_period_us":dist([m["refresh_period_us"] for m in measures]),
            "display_us":dist([m["display_us"] for m in measures]),"submit_us":dist([m["submit_us"] for m in measures]),
            "query_us":dist([(r["AfterQuery"]-r["AfterCPU"])/1000 for r in core_rows if r["Eligible"]]),
            "observer_cpu_bracket_us":dist([(r["AfterCPU"]-r["At"])/1000 for r in core_rows if r["Eligible"]]),
            "long_count":len(long),"long_rate_per_1000":len(long)*1000/len(measures),
            "activity_counts":totals if mode=="phases" else None,
            "pairs_with_newer_stock_gpu_sample":sum(m["stock_gpu_draw_us"][1] is not None for m in measures),
            "regular_present_held_transfer":held_transfers(measures) if mode=="phases" else None,
            "long_cpu_measured":sum(m["cpu_ok"] for m in long),"long_cpu_missing":sum(not m["cpu_ok"] for m in long),
            "long":long,"exclusions":dict(reasons)}

def held_transfers(measures):
    """Consecutive exact OS updates <=50 ms while accepted source PTS at draw stays constant."""
    runs=[]
    current=None
    for m in measures:
        a,b=m["draw_transfer_pts_100ns"]
        if m["display_us"]>50_000 or a<0 or a!=b:
            current=None
            continue
        if not current or current["last_seq"]!=m["submit_seq"][0] or current["pts_100ns"]!=a:
            current={"first_seq":m["submit_seq"][0],"first_media_us":m["media_us"][0],"display_sum_us":0,
                     "pts_100ns":a,"pairs":0,"new_transfers":0,"overlay_passes":0,"labels_built":0}
            runs.append(current)
        current.update(last_seq=m["submit_seq"][1],last_media_us=m["media_us"][1])
        current["display_sum_us"]+=m["display_us"]
        current["pairs"]+=1
        current["new_transfers"]+=m["draw_published_delta"]
        current["overlay_passes"]+=m["draw_overlay_passes"]
        current["labels_built"]+=m["draw_labels_built"]
    return [r for r in runs if r["pairs"]>=3 and r["display_sum_us"]>=100_000 and r["last_media_us"]>r["first_media_us"]]
