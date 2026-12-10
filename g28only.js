var $=function(s,c){return document.querySelectorAll(s)};var $$=function(s,c){return document.querySelectorAll(s)};var fetch=function(){return Promise.resolve({ok:true,json:function(){return Promise.resolve({})}})};var toast=function(){};var escHtml=function(x){return x};var go=function(){};
/* ---------- Modality bridge settings (G28) ----------
   Vision / Audio / Video tabs over the live GET /dashboard/feeds/modality-bridge
   feed. Toggles PATCH /api/settings/modality with the gateway key typed in the
   card's own field — sent once with the request, never stored. */
function mbOpenTab(mod){
  $$("#mbTabs [role="tab"]").forEach(function(t){
    var on = t.getAttribute("data-mb-tab") === mod;
    t.classList.toggle("on", on);
    t.setAttribute("aria-selected", on);
  });
  ["vision","audio","video"].forEach(function(m){
    var p = $("#mbPanel-"+m);
    if(p) p.style.display = (m === mod) ? "" : "none";
  });
}
function mbStat(mod, name, n){
  var el = $("#mbStat-"+mod+"-"+name);
  if(el) el.textContent = n == null ? "—" : String(n);
}
function loadModalityBridge(){
  fetch("/dashboard/feeds/modality-bridge").then(function(r){
    if(!r.ok) throw new Error("HTTP "+r.status);
    return r.json();
  }).then(function(d){
    var err = $("#mbFeedError");
    if(err) err.style.display = "none";
    if(!d) return;
    var mods = Array.isArray(d.modalities) ? d.modalities : [];
    mods.forEach(function(m){
      var chip = $("#mbChip-"+m.modality);
      var st = $("#mbStatus-"+m.modality);
      var tog = $("#mbToggle-"+m.modality);
      if(chip){
        chip.className = "status-chip " + (m.enabled ? "ok" : "off");
        chip.textContent = (m.enabled ? "Bridge enabled" : "Bridge not enabled") + " · " + escHtml(m.label);
      }
      if(st) st.textContent = m.status ? escHtml(m.status) : "";
      if(tog){
        tog.setAttribute("aria-checked", m.enabled ? "true" : "false");
        tog.onclick = function(){ mbToggle(m.modality, !m.enabled); };
      }
      var modelEl = $("#mbModel-"+m.modality);
      if(modelEl){
        if(m.model){ modelEl.textContent = escHtml(m.model) + (m.provider ? " via " + escHtml(m.provider) : ""); }
        else { modelEl.textContent = "No pinned model — the bridge picks a capable model from the pool"; }
      }
      var s = d.stats || {};
      mbStat(m.modality, "describes-attempted", s.describes_attempted);
      mbStat(m.modality, "describes-succeeded", s.describes_succeeded);
      mbStat(m.modality, "describes-failed", s.describes_failed);
      mbStat(m.modality, "transcribes-attempted", s.transcribes_attempted);
      mbStat(m.modality, "transcribes-succeeded", s.transcribes_succeeded);
      mbStat(m.modality, "transcribes-failed", s.transcribes_failed);
      mbStat(m.modality, "cache-hits", s.cache_hits);
      mbStat(m.modality, "cache-misses", s.cache_misses);
      mbStat(m.modality, "direct", s.direct);
      mbStat(m.modality, "reroute", s.reroute);
      mbStat(m.modality, "unbridged", s.unbridged);
    });
    var sl = $("#mbStatusLine");
    if(sl) sl.textContent = "Bridge status live (GET /dashboard/feeds/modality-bridge).";
  }).catch(function(err){
    var sl = $("#mbStatusLine");
    if(sl) sl.textContent = "Bridge status unavailable — the feed could not be reached.";
    var err = $("#mbFeedError");
    if(err){ err.textContent = "Could not load bridge status: " + escHtml(err.message); err.style.display = ""; }
  });
}
function mbToggle(mod, enable){
  var keyEl = $("#mbKeyInput");
  var key = keyEl ? keyEl.value.trim() : "";
  if(!key){
    if(keyEl) keyEl.focus();
    toast("Type your gateway key first — bridge toggles need it, and it is never stored.");
    return;
  }
  var body;
  if(mod === "vision") body = {bridges: {describe: {enabled: enable}}};
  else if(mod === "audio") body = {bridges: {transcribe: {enabled: enable}}};
  else body = {bridges: {video: enable}};
  var msg = $("#mbMsg");
  if(msg) msg.textContent = "Working…";
  fetch("/api/settings/modality", {
    method: "PATCH",
    headers: {"Content-Type": "application/json", "Authorization": "Bearer " + key},
    body: JSON.stringify(body)
  }).then(function(r){
    if(keyEl) keyEl.value = "";
    return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
  }).then(function(res){
    if(msg) msg.textContent = "";
    if(!res.ok){ if(msg) msg.textContent = "Toggle failed (HTTP " + res.status + ")"; return; }
    toast("Modality bridge updated.");
    loadModalityBridge();
  }).catch(function(err){
    if(keyEl) keyEl.value = "";
    if(msg) msg.textContent = "Toggle failed: " + (err && err.message ? err.message : "fetch failed");
  });
}
