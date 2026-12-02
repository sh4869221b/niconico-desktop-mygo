"""Actual calls and viewport row samples; no attribution of pixels or physical display."""
COUNT_FIELDS='PanelCalls FollowEvaluations HighlightEvaluations HighlightChanges HighlightedRows MarkerRows AutoScrollRequests AnchorRestores ManualScrollInputs SelectionInputs OverlayCalls OverlayLabels ViewportSamples ViewportChanges'.split()
def activity_report(rows,flags):
 issues=[];totals={k:0 for k in COUNT_FIELDS};last=None;rect=[]
 for row in rows:
  a=row['Draw'].get('Activity',{})
  if a.get('Source')!=row['Draw']['Source'] or any(type(a.get(k)) is not int or a[k]<0 for k in COUNT_FIELDS):issues.append('missing actual activity association');last=None;continue
  if last:
   for k in COUNT_FIELDS:
    delta=a[k]-last[k]
    if delta<0:issues.append('actual activity counter regression')
    totals[k]+=delta
  last=a
 if rows and not issues:
  if totals['PanelCalls']<=0 or totals['ViewportSamples']<=0:issues.append('visible list activity missing')
  if flags==2 and any(totals[k] for k in ('HighlightEvaluations','HighlightChanges','HighlightedRows','MarkerRows','AutoScrollRequests','OverlayCalls','OverlayLabels')):issues.append('OFF actual automatic activity observed')
  if flags==7 and any(totals[k]<=0 for k in ('HighlightEvaluations','HighlightedRows','MarkerRows','AutoScrollRequests','OverlayCalls','OverlayLabels')):issues.append('ON actual automatic activity missing')
  if any(totals[k] for k in ('ManualScrollInputs','SelectionInputs','AnchorRestores')):issues.append('manual input or anchor restore inside comparison window')
 return dict(counts=totals,first=rows[0]['Draw'].get('Activity') if rows else None,last=last,problems=sorted(set(issues)),viewport_units='visible row index range; not pixels')
