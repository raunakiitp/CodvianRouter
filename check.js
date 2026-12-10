
(function(){
  "use strict";
  var $ = function(s, c){ return (c||document).querySelector(s); };
  var $$ = function(s, c){ return Array.prototype.slice.call((c||document).querySelectorAll(s)); };

  /* ---------- Admin auth (M10-0) ----------
     Every admin-scoped dashboard POST (guard.go Scopes ["admin"])
     must carry Authorization: Bearer <gateway key>. The key is typed
     fresh per action into the sidebar Operator key field
     (#operatorKeyInput), read once here and cleared either way —
     never stored, never persisted, never sent on a GET. Returns the
     header object for the fetch, or null (after an honest toast) when
     no key was typed, so the caller aborts before sending an
     unauthenticated request the server would 401. Later M10 slices
     wire their new admin POSTs (combos, quota-pools, teams, webhooks)
     through this same helper — no new key input per section. */
  function adminHeaders(){
    var el = $("#operatorKeyInput");
    var key = el ? el.value.trim() : "";
    if(el) el.value = ""; /* never retain the typed key */
    if(!key){
      toast("Type your gateway key in the sidebar Operator key field first — admin actions need it, and it is never stored.");
      return null;
    }
    return {"Content-Type": "application/json", "Authorization": "Bearer " + key};
  }

  /* Admin-scoped GET loads (quota intelligence, budget-template list,
     eval suites/comparisons/trends) read the SAME sidebar operator key
     (#operatorKeyInput), typed fresh, read once per load and cleared —
     never stored. Unlike adminHeaders() they do not toast when no key
     was typed: a read-only load without a key may still try, and the
     server's 401 tells the view to show its key card. */
  function adminGetHeaders(){
    var el = $("#operatorKeyInput");
    var key = el ? el.value.trim() : "";
    if(el) el.value = ""; /* never retain the typed key */
    if(!key) return null;
    return {"Content-Type": "application/json", "Authorization": "Bearer " + key};
  }

  /* ---------- Dashboard login (B3-04) ----------
     The dashboard has an operator password + session. With no
     password set the feeds are open (the probe below answers 200);
     once a password is set every feed needs a session cookie (or an
     admin gateway key) and a 401 here means "show the login
     overlay". Setup needs the admin key via adminHeaders(); change
     needs the current password; logout ends the session. Passwords
     are never stored or logged — the fields are cleared after every
     attempt, success or failure. Errors are OpenAI-shaped
     ({error: {message}}), so the message is read from there. */
  function dashAuthErrText(d, status, fallback){
    if(d && d.error && d.error.message) return d.error.message;
    return fallback + " (HTTP " + status + ").";
  }
  function dashAuthShowOverlay(show){
    var ov = $("#dashLoginOverlay");
    if(ov) ov.style.display = show ? "flex" : "none";
  }
  function dashAuthProbe(){
    fetch("/dashboard/overview", {credentials: "include"}).then(function(r){
      if(r.status === 401){ dashAuthShowOverlay(true); var pw = $("#dashLoginPw"); if(pw) pw.focus(); }
    }).catch(function(){ /* feed unreachable — the normal loaders report it; no overlay */ });
  }
  function dashAuthLogin(){
    var pwEl = $("#dashLoginPw"); var msg = $("#dashLoginMsg");
    var pw = pwEl ? pwEl.value : "";
    if(pwEl) pwEl.value = "";
    if(!pw){ if(msg) msg.textContent = "Type the operator password first."; return; }
    /* The login NAMES the operator: with a name the session binds to that
       operator account (RBAC reads a named identity); an empty name falls
       back to the shared dashboard password. */
    var opEl = $("#dashLoginOperator");
    var op = opEl ? opEl.value.trim() : "";
    fetch("/dashboard/auth/login", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(op ? {operator: op, password: pw} : {password: pw})}).then(function(r){
      if(r.ok){ location.reload(); return; }
      return r.json().catch(function(){ return {}; }).then(function(d){
        if(msg) msg.textContent = (r.status === 429 ? "Too many failed logins — try again in a minute." : dashAuthErrText(d, r.status, "Login failed"));
      });
    }).catch(function(err){ if(msg) msg.textContent = "Login failed: " + (err && err.message ? err.message : "fetch failed"); });
  }
  function dashAuthSetup(){
    var headers = adminHeaders();
    if(!headers) return;
    var pwEl = $("#dashSetupPw"); var pw = pwEl ? pwEl.value : "";
    if(pwEl) pwEl.value = "";
    if(!pw){ toast("Type a new password first (at least 12 characters)."); return; }
    fetch("/dashboard/auth/setup", {method: "POST", headers: headers, body: JSON.stringify({password: pw})}).then(function(r){
      if(r.ok){ toast("Dashboard password set — feeds now need a login."); return; }
      return r.json().catch(function(){ return {}; }).then(function(d){ toast(dashAuthErrText(d, r.status, "Could not set the password")); });
    }).catch(function(err){ toast("Could not set the password: " + (err && err.message ? err.message : "fetch failed")); });
  }
  function dashAuthChange(){
    var curEl = $("#dashChangeCurrent"); var newEl = $("#dashChangeNew"); var msg = $("#dashAuthMsg");
    var cur = curEl ? curEl.value : ""; var nw = newEl ? newEl.value : "";
    if(curEl) curEl.value = ""; if(newEl) newEl.value = "";
    if(!cur || !nw){ if(msg) msg.textContent = "Type the current password and a new password."; return; }
    fetch("/dashboard/auth/change", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({current_password: cur, new_password: nw})}).then(function(r){
      if(r.ok){ if(msg) msg.textContent = "Password changed — log in again with the new password."; toast("Password changed — log in again."); return; }
      return r.json().catch(function(){ return {}; }).then(function(d){ var m = dashAuthErrText(d, r.status, "Could not change the password"); if(msg) msg.textContent = m; });
    }).catch(function(err){ if(msg) msg.textContent = "Could not change the password: " + (err && err.message ? err.message : "fetch failed"); });
  }
  function dashAuthLogout(){
    fetch("/dashboard/auth/logout", {method: "POST"}).then(function(){ location.reload(); }).catch(function(){ location.reload(); });
  }

  /* ---------- Toast ---------- */
  var toastTimer = null;
  function toast(msg){
    var t = $("#toast"); t.textContent = msg; t.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function(){ t.classList.remove("show"); }, 2400);
  }

  /* ---------- Navigation ---------- */
  var titles = { overview:"Overview", providers:"Providers", models:"Models", autorouter:"Auto-router", strategies:"Routing strategies", cooldown:"Cooldown", coalescing:"Coalescing", concurrency:"Concurrency", pools:"Connection pools", plugins:"Plugins", mcp:"MCP & CLI", a2a:"A2A", keys:"API Keys", logs:"Logs", costs:"Costs", quota:"Quota Intelligence", benchmark:"Benchmark", verification:"Verification", settings:"Settings", combos:"Combos", cache:"Cache", resilience:"Resilience", health:"Health", webhooks:"Webhooks", analytics:"Analytics", batch:"Batch", responses:"Responses", audit:"Audit", "org-teams":"Organizations & Teams", "eval-schedules":"Evaluation Schedules", "guardrails":"Guardrails", "cost-estimation":"Cost Estimation", "org-actions":"Organization / Team actions", "operators":"Operator accounts", "translators":"Translators", "prices":"Price book", "compression":"Compression" };
  var viewTimer = null;
  function loadQuotaIntelligence(useKey){
  /* GET /api/quota/intelligence is admin-scoped (guard.go), so the
     load sends the sidebar operator key: with a keyed Load (useKey
     true) adminHeaders() reads and clears it and aborts with a toast
     when none was typed; Refresh/Clear/go() send the key when the
     field holds one (adminGetHeaders) and let the server answer
     otherwise. The key is never stored. */
  var headers = null;
  if(useKey){ headers = adminHeaders(); if(!headers) return; }
  else { headers = adminGetHeaders(); }
  var fetchOpts = headers ? {headers: headers} : undefined;
  var params = [];
  if($("#quotaFreeTierOnly").checked) params.push("free_tier_only=true");
  var pool = ($("#quotaPoolId")||{value:""}).value.trim();
  var key = ($("#quotaKeyId")||{value:""}).value.trim();
  if(pool) params.push("pool_id="+encodeURIComponent(pool));
  if(key) params.push("key_id="+encodeURIComponent(key));
  var url = "/api/quota/intelligence"+(params.length?"?"+params.join("&"):"");
  fetch(url, fetchOpts).then(function(r){
    if(r.status === 401 || r.status === 403){
      var kc = $("#quotaKeyCard"); if(kc) kc.style.display = "block";
      throw new Error("needs-key");
    }
    if(!r.ok) throw new Error("HTTP "+r.status);
    return r.json();
  }).then(function(d){
    var filters = d.filters||{};
    $("#quotaFreeTierOnly").checked = !!filters.free_tier_only;
    if(filters.pool_id) $("#quotaPoolId").value = filters.pool_id;
    if(filters.key_id) $("#quotaKeyId").value = filters.key_id;
    var gen = d.generated_at? new Date(d.generated_at).toLocaleString() : "—";
    var counts = {pools: d.pools? d.pools.length : 0, schedules: d.schedules? d.schedules.length : 0, keys: d.key_budgets? d.key_budgets.length : 0, internal: d.internal_budgets? d.internal_budgets.length : 0};
    $("#quotaSummary").innerHTML =
      '<div style="display:flex; gap:14px; flex-wrap:wrap">'+
      '<div style="flex:1; min-width:150px; background:var(--surface-2); border:0; border-radius:14px; padding:12px 14px"><div style="font-size:12px; color:var(--text-3)">Pools</div><div style="font-size:18px; font-weight:700; font-variant-numeric:tabular-nums">'+counts.pools+'</div></div>'+
      '<div style="flex:1; min-width:150px; background:var(--surface-2); border:0; border-radius:14px; padding:12px 14px"><div style="font-size:12px; color:var(--text-3)">Schedules</div><div style="font-size:18px; font-weight:700; font-variant-numeric:tabular-nums">'+counts.schedules+'</div></div>'+
      '<div style="flex:1; min-width:150px; background:var(--surface-2); border:0; border-radius:14px; padding:12px 14px"><div style="font-size:12px; color:var(--text-3)">Key budgets</div><div style="font-size:18px; font-weight:700; font-variant-numeric:tabular-nums">'+counts.keys+'</div></div>'+
      '<div style="flex:1; min-width:150px; background:var(--surface-2); border:0; border-radius:14px; padding:12px 14px"><div style="font-size:12px; color:var(--text-3)">Internal budgets</div><div style="font-size:18px; font-weight:700; font-variant-numeric:tabular-nums">'+counts.internal+'</div></div>'+
      '<div style="flex:1; min-width:150px; background:var(--surface-2); border:0; border-radius:14px; padding:12px 14px"><div style="font-size:12px; color:var(--text-3)">Updated</div><div style="font-size:12px; font-variant-numeric:tabular-nums">'+escHtml(gen)+'</div></div>'+
      '</div>';
    renderQuotaPools(d.pools||[]);
    renderQuotaSchedules(d.schedules||[]);
    renderQuotaKeyBudgets(d.key_budgets||[]);
    renderQuotaInternalBudgets(d.internal_budgets||[]);
    renderQuotaFreeTier(d.pools||[]);
  }).catch(function(err){
    if(err && err.message === "needs-key"){
      /* Auth refused: show the key card and an honest state, not a
         red failure painted into every body — no key is an expected
         condition, not a crash. */
      $("#quotaViewPoolsBody").innerHTML = '<p style="color:var(--text-2)">Quota intelligence needs an admin-scoped gateway key — type it in the sidebar Operator key field.</p>';
      $("#quotaSummary").innerHTML = "";
      return;
    }
    $("#quotaViewPoolsBody").innerHTML = '<p style="color:var(--red); font-weight:600">Error loading quota intelligence: '+escHtml(err.message)+'</p>';
    $("#quotaSchedulesBody").innerHTML = "";
    $("#quotaKeyBudgetsBody").innerHTML = "";
    $("#quotaInternalBudgetsBody").innerHTML = "";
    $("#quotaFreeTierBody").innerHTML = "";
    $("#quotaSummary").innerHTML = '<p style="color:var(--red); font-weight:600">Error loading quota intelligence: '+escHtml(err.message)+'</p>';
  });
}
function renderQuotaPools(pools){
  var el = $("#quotaViewPoolsBody");
  if(!pools.length){ el.innerHTML = '<p style="color:var(--text-2)">No quota pools.</p>'; return; }
  var rows = pools.map(function(p){
    var stateClass = p.state==="exhausted"? "off" : (p.state==="approaching_limit"? "warn" : (p.state==="unknown"? "off" : "ok"));
    var stateDot = p.state==="exhausted"? "red" : (p.state==="approaching_limit"? "amber" : (p.state==="unknown"? "grey" : "green"));
    var prov = p.provenance||{};
    var obs = prov.observation_time? new Date(prov.observation_time).toLocaleString() : "—";
    var conf = prov.confidence != null? (Math.round(prov.confidence*100)+"%") : "—";
    return '<div style="border:0; border-radius:10px; padding:10px 12px; margin-bottom:8px; background:var(--surface-2); display:flex; justify-content:space-between; align-items:flex-start; gap:10px"><div style="min-width:0"><div style="font-weight:600">'+escHtml(p.name||p.id||"(unnamed)")+'</div><div style="font-size:12px; color:var(--text-3); margin-top:2px">'+escHtml(p.id)+" · saturation "+((p.saturation_threshold||0.5)*100).toFixed(0)+"%</div></div><div style=\"display:flex; gap:8px; align-items:center\"><span class=\"status-chip "+stateClass+'"><span class="dot '+stateDot+'"></span>'+escHtml(p.state)+'</span><div style="font-size:11px; color:var(--text-3); margin-left:6px">source: '+escHtml(prov.source||"—")+' · '+escHtml(conf)+' · '+escHtml(obs)+'</div></div></div>';
  });
  el.innerHTML = rows.join("");
}
function renderQuotaSchedules(schedules){
  var el = $("#quotaSchedulesBody");
  if(!schedules.length){ el.innerHTML = '<p style="color:var(--text-2)">No quota schedules.</p>'; return; }
  var rows = schedules.map(function(s){
    var stateClass = s.state==="exhausted"? "off" : (s.state==="approaching_limit"? "warn" : "ok");
    var stateDot = s.state==="exhausted"? "red" : (s.state==="approaching_limit"? "amber" : "green");
    return '<div style="border:0; border-radius:10px; padding:10px 12px; margin-bottom:8px; background:var(--surface-2); display:flex; justify-content:space-between; align-items:center; gap:10px"><div style="min-width:0"><div style="font-weight:600">'+escHtml(s.label||s.id||"(unnamed)")+'</div><div style="font-size:12px; color:var(--text-3); margin-top:2px">'+escHtml(s.mode||"")+" · "+escHtml(s.verdict||"")+'</div></div><span class="status-chip '+stateClass+'"><span class="dot '+stateDot+'"></span>'+escHtml(s.state)+'</span></div>';
  });
  el.innerHTML = rows.join("");
}
function renderQuotaKeyBudgets(budgets){
  var el = $("#quotaKeyBudgetsBody");
  if(!budgets.length){ el.innerHTML = '<p style="color:var(--text-2)">No key budgets.</p>'; return; }
  var rows = budgets.map(function(b){
    var st = b.key_budget_status||{};
    var pct = st.limit_usd>0? Math.round(st.spent_usd/st.limit_usd*100) : 0;
    var stateClass = st.at_limit? "off" : (st.warning_reached? "warn" : "ok");
    var stateDot = st.at_limit? "red" : (st.warning_reached? "amber" : "green");
    var prov = b.provenance||{};
    return '<div style="border:0; border-radius:10px; padding:10px 12px; margin-bottom:8px; background:var(--surface-2); display:flex; justify-content:space-between; align-items:flex-start; gap:10px"><div style="min-width:0"><div style="font-weight:600">'+escHtml(b.name||b.key_id||"(unnamed)")+'</div><div style="font-size:12px; color:var(--text-3); margin-top:2px">'+escHtml(b.key_id)+" · $"+st.spent_usd.toFixed(4)+" / $"+st.limit_usd.toFixed(4)+" ("+pct+"%)"+(st.unpriced_models&&st.unpriced_models.length?" · "+st.unpriced_models.length+" unpriced":"")+'</div></div><span class="status-chip '+stateClass+'"><span class="dot '+stateDot+'"></span>'+escHtml(b.state)+'</span></div>';
  });
  el.innerHTML = rows.join("");
}
function renderQuotaInternalBudgets(budgets){
  var el = $("#quotaInternalBudgetsBody");
  if(!budgets.length){ el.innerHTML = '<p style="color:var(--text-2)">No internal budgets.</p>'; return; }
  var rows = budgets.map(function(b){
    var pct = b.budget_value>0? Math.round(b.consumed/b.budget_value*100) : 0;
    var stateClass = pct>=100? "off" : (pct>=80? "warn" : "ok");
    var stateDot = pct>=100? "red" : (pct>=80? "amber" : "green");
    return '<div style="border:0; border-radius:10px; padding:10px 12px; margin-bottom:8px; background:var(--surface-2); display:flex; justify-content:space-between; align-items:flex-start; gap:10px"><div style="min-width:0"><div style="font-weight:600">'+escHtml(b.name||b.id||"(unnamed)")+'</div><div style="font-size:12px; color:var(--text-3); margin-top:2px">'+escHtml(b.scope||"")+" · target "+escHtml(b.target||"")+" · "+escHtml(b.budget_unit||"")+'</div></div><span class="status-chip '+stateClass+'"><span class="dot '+stateDot+'"></span>'+escHtml(b.state)+"</span></div>";
  });
  el.innerHTML = rows.join("");
}
function renderQuotaFreeTier(pools){
  var el = $("#quotaFreeTierBody");
  var free = pools.filter(function(p){ return p.id&&p.id.indexOf("free-tier-")===0; });
  if(!free.length){ el.innerHTML = '<p style="color:var(--text-2)">No catalog free-tier providers detected.</p>'; return; }
  var rows = free.map(function(p){
    return '<div style="border:0; border-radius:10px; padding:10px 12px; margin-bottom:8px; background:var(--surface-2); display:flex; justify-content:space-between; align-items:center; gap:10px"><div style="min-width:0"><div style="font-weight:600">'+escHtml(p.name)+'</div><div style="font-size:12px; color:var(--text-3); margin-top:2px">'+escHtml(p.id)+" · source: catalog_free_tier · state: "+escHtml(p.state)+'</div></div><span class="status-chip off"><span class="dot grey"></span>'+escHtml(p.state)+'</span></div>';
  });
  el.innerHTML = rows.join("");
}
/* ---------- A11 Organizations & Teams: live from /api/org ---------- */
var orgTeamsKeyed = false; /* last successful load sent an admin key */

function escHtmlOrg(v){ return escHtml(v==null? "": v); }

function orgTeamsRender(orgs, teams){
  var ob = $("#orgsBody");
  if(ob){
    if(!orgs || !orgs.length){
      ob.innerHTML = "";
      $("#orgsEmpty").style.display = "";
      $("#orgsMeta").textContent = orgs? orgs.length + " organizations" : "0 organizations";
    } else {
      $("#orgsEmpty").style.display = "none";
      $("#orgsMeta").textContent = orgs.length + " organizations";
      var rows = orgs.map(function(o){
        var roles = o.roles? Object.keys(o.roles).length : 0;
        return "<tr><td style=\"font-weight:600\">"+escHtmlOrg(o.name)+"</td>"+
          "<td class=\"num\">"+o.team_count+"</td>"+
          "<td class=\"num\">"+(o.default_budget_usd>0? "$"+o.default_budget_usd.toFixed(2): "\u2014")+"</td>"+
          "<td style=\"font-size:12px; color:var(--text-3)\">"+escHtmlOrg(o.created_at? new Date(o.created_at).toLocaleDateString(): "\u2014")+"</td>"+
          "<td class=\"num\">"+roles+"</td>"+"<td><button class='btn small' data-org-manage='"+escHtmlOrg(o.id||"")+"'>Manage</button></td></tr>";
      }).join("");
      ob.innerHTML = rows;
    }
  }
  var tb = $("#teamsBody");
  if(tb){
    if(!teams || !teams.length){
      tb.innerHTML = "";
      $("#teamsEmpty").style.display = "";
      $("#teamsMeta").textContent = "0 teams";
    } else {
      $("#teamsEmpty").style.display = "none";
      $("#teamsMeta").textContent = teams.length + " teams";
      var trows = teams.map(function(t){
        var members = t.roles? Object.keys(t.roles).length : 0;
        return "<tr><td style=\"font-weight:600\">"+escHtmlOrg(t.name)+"</td>"+
          "<td style=\"font-size:12px; color:var(--text-3)\">"+escHtmlOrg(t.org_id)+"</td>"+
          "<td class=\"num\">"+(t.budget_usd>0? "$"+t.budget_usd.toFixed(2): "\u2014")+"</td>"+
          "<td style=\"font-size:12px\">"+(t.allowed_models&&t.allowed_models.length? t.allowed_models.join(", "): "\u2014")+"</td>"+
          "<td style=\"font-size:12px\">"+(t.allowed_strategies&&t.allowed_strategies.length? t.allowed_strategies.join(", "): "\u2014")+"</td>"+
          "<td class=\"num\">"+members+"</td>"+
          "<td style=\"font-size:12px; color:var(--text-3)\">"+escHtmlOrg(t.created_at? new Date(t.created_at).toLocaleDateString(): "\u2014")+"</td></tr>";
      }).join("");
      tb.innerHTML = trows;
    }
  }
}

function orgTeamsLoad(){
  var headers = adminHeaders();
  if(!headers) return; /* adminHeaders already toasted */
  fetch("/api/org", {headers: headers}).then(function(r){
    if(r.status === 401 || r.status === 403){
      $("#orgTeamsKeyCard").style.display = "";
      $("#orgTeamsErrorCard").style.display = "none";
      $("#orgsBody").innerHTML = ""; $("#teamsBody").innerHTML = "";
      $("#orgsEmpty").style.display = ""; $("#teamsEmpty").style.display = "";
      $("#orgsMeta").textContent = "Sign in with an admin key";
      $("#teamsMeta").textContent = "";
      return;
    }
    if(!r.ok){ throw new Error("HTTP " + r.status); }
    return r.json();
  }).then(function(d){
    orgTeamsKeyed = true;
    $("#orgTeamsKeyCard").style.display = "none";
    $("#orgTeamsErrorCard").style.display = "none";
    orgTeamsRender(d.orgs || [], d.teams || []);
  }).catch(function(err){
    $("#orgTeamsError").textContent = "Could not load orgs/teams: " + (err && err.message? err.message: "fetch failed");
    $("#orgTeamsErrorCard").style.display = "";
  });
}

if($("#orgTeamsRefreshBtn")){ $("#orgTeamsRefreshBtn").addEventListener("click", function(){ orgTeamsLoad(); }); }
if($("#orgTeamsLoadBtn")){ $("#orgTeamsLoadBtn").addEventListener("click", function(){ orgTeamsLoad(); }); }
/* org action forms: create org/team, bind/unbind key, set role (live endpoints). */
function orgActionMsg(id, msg){
  var el = $("#" + id); if(el) el.textContent = msg || "";
}
function orgActionResult(id, ok, msg){
  var el = $("#" + id); if(el){ el.textContent = (ok? "OK: " : "Error: ") + (msg||""); el.style.color = ok? "var(--green)" : "var(--red)"; }
}
function orgJsonBody(form){
  var out = {};
  var inputs = form.querySelectorAll("input");
  for(var i = 0; i < inputs.length; i++){
    var inp = inputs[i];
    if(!inp.name && !inp.id) continue;
    var key = inp.name || inp.id;
    var v = inp.value.trim();
    if(key === "allowed_models" || key === "allowed_strategies"){
      out[key] = v? v.split(",").map(function(s){ return s.trim(); }).filter(function(s){ return s !== ""; }) : [];
    } else if(key === "default_budget_usd" || key === "budget_usd"){
      out[key] = v === ""? 0 : parseFloat(v);
    } else {
      out[key] = v;
    }
  }
  return out;
}
function orgPost(path, body, msgId, onOk){
  var headers = adminHeaders();
  if(!headers) return;
  fetch(path, {method: "POST", headers: headers, body: JSON.stringify(body)}).then(function(r){
    if(r.status === 401 || r.status === 403){ orgActionResult(msgId, false, "401/403 — admin key required"); return; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j&&j.error&&j.error.message? ": "+j.error.message: "")); }); }
    return r.json();
  }).then(function(d){
    orgActionResult(msgId, true, JSON.stringify(d));
    if(onOk) onOk(d);
  }).catch(function(err){
    orgActionResult(msgId, false, err && err.message? err.message: "request failed");
  });
}

$("#orgCreateForm").addEventListener("submit", function(e){
  e.preventDefault();
  var body = orgJsonBody(e.target);
  orgPost("/api/org", body, "orgCreateMsg");
});
$("#teamCreateForm").addEventListener("submit", function(e){
  e.preventDefault();
  var body = orgJsonBody(e.target);
  orgPost("/api/org/teams", body, "teamCreateMsg");
});
$("#teamBindForm").addEventListener("submit", function(e){
  e.preventDefault();
  var tid = $("#bindTeamId").value.trim(), kid = $("#bindKeyId").value.trim();
  if(!tid || !kid){ orgActionResult("bindMsg", false, "team_id and key_id required"); return; }
  orgPost("/api/org/teams/" + encodeURIComponent(tid) + "/bind", {key_id: kid}, "bindMsg");
});
$("#teamUnbindBtn").addEventListener("click", function(){
  var tid = $("#unbindTeamId").value.trim(), kid = $("#unbindKeyId").value.trim();
  if(!tid || !kid){ orgActionResult("bindMsg", false, "team_id and key_id required"); return; }
  orgPost("/api/org/teams/" + encodeURIComponent(tid) + "/unbind", {key_id: kid}, "bindMsg");
});
$("#roleSetForm").addEventListener("submit", function(e){
  e.preventDefault();
  var orgId = $("#roleOrgId").value.trim(), teamId = $("#roleTeamId").value.trim(), member = $("#roleMember").value.trim(), role = $("#roleRole").value.trim();
  if(!member || !role){ orgActionResult("roleMsg", false, "member and role required"); return; }
  var body = {member: member, role: role};
  var path = orgId? ("/api/org/" + encodeURIComponent(orgId) + "/roles") : ("/api/org/teams/" + encodeURIComponent(teamId) + "/roles");
  orgPost(path, body, "roleMsg");
});

/* Org audit log: live from GET /api/org/audit, newest first, limit control. */
function orgAuditLoad(){
  var headers = adminHeaders();
  if(!headers) return;
  var limit = $("#orgAuditLimit").value.trim() || "50";
  fetch("/api/org/audit?limit=" + encodeURIComponent(limit), {headers: headers}).then(function(r){
    if(r.status === 401 || r.status === 403){ $("#orgAuditBody").innerHTML = ""; $("#orgAuditEmpty").style.display = ""; $("#orgAuditError").textContent = "401/403 — admin key required"; $("#orgAuditError").style.display = ""; return; }
    if(!r.ok){ throw new Error("HTTP " + r.status); }
    return r.json();
  }).then(function(d){
    var entries = d && d.audit? d.audit : (Array.isArray(d)? d : []);
    var tb = $("#orgAuditBody");
    tb.innerHTML = "";
    if(!entries.length){ $("#orgAuditEmpty").style.display = ""; $("#orgAuditError").style.display = "none"; return; }
    $("#orgAuditEmpty").style.display = "none"; $("#orgAuditError").style.display = "none";
    $("#orgAuditMeta").textContent = entries.length + " entries (newest first)";
    var rows = entries.map(function(e){
      return "<tr><td style=\"font-size:12px; color:var(--text-3)\">"+escHtmlOrg(e.at)+"</td>"+
        "<td style=\"font-size:12px\">"+escHtmlOrg(e.actor)+"</td>"+
        "<td style=\"font-size:12px; font-weight:600\">"+escHtmlOrg(e.action)+"</td>"+
        "<td style=\"font-size:12px\">"+escHtmlOrg(e.target)+"</td>"+
        "<td style=\"font-size:12px; color:var(--text-2)\">"+escHtmlOrg(e.detail)+"</td></tr>";
    }).join("");
    tb.innerHTML = rows;
  }).catch(function(err){
    $("#orgAuditError").textContent = "Could not load audit: " + (err && err.message? err.message: "fetch failed");
    $("#orgAuditError").style.display = "";
  });
}
if($("#orgAuditLoadBtn")){ $("#orgAuditLoadBtn").addEventListener("click", orgAuditLoad); }

/* ---------- A9.4 Organization surfaces ----------
   Org invites, org select, org/team edit+delete, role list/remove and
   org/team analytics — all live against the org API. Every admin GET
   reads the sidebar operator key once via adminGetHeaders() and shows
   its key card on 401/403; every mutation goes through adminHeaders().
   The single-use invite token is rendered ONCE at creation and never
   again afterwards. */
function oiMsg(id, ok, msg){
  var el = $("#" + id); if(!el) return;
  el.textContent = (ok === null ? "" : (ok ? "OK: " : "Error: ")) + (msg || "");
  el.style.color = (ok === null ? "var(--text-2)" : (ok ? "var(--green)" : "var(--red)"));
}
function oiInviteCreate(){
  var team = ($("#oiInviteTeamId") || {value:""}).value.trim();
  var role = ($("#oiInviteRole") || {value:""}).value.trim();
  if(!team || !role){ oiMsg("oiInviteMsg", false, "team id and role required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/teams/" + encodeURIComponent(team) + "/invites", {method:"POST", headers:headers, body: JSON.stringify({role: role})}).then(function(r){
    if(r.status === 401 || r.status === 403){ var k1 = $("#oiKeyCard"); if(k1) k1.style.display = ""; oiMsg("oiInviteMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){
    if(!d) return;
    var kc = $("#oiKeyCard"); if(kc) kc.style.display = "none";
    oiMsg("oiInviteMsg", true, "invite " + (d.id || "") + " created for " + (d.role || role));
    var out = $("#oiInviteTokenOut");
    if(out){ out.style.display = ""; out.innerHTML = "Invite token (shown once): <span id='oiInviteTokenValue'>" + escHtml(d.token || "") + "</span>"; }
    var note = $("#oiInviteTokenNote"); if(note) note.style.display = "";
  }).catch(function(err){ oiMsg("oiInviteMsg", false, err && err.message ? err.message : "request failed"); });
}
function oiInviteList(){
  var team = ($("#oiInviteTeamId") || {value:""}).value.trim();
  if(!team){ oiMsg("oiInviteListMsg", false, "team id required"); return; }
  var headers = adminGetHeaders();
  fetch("/api/org/teams/" + encodeURIComponent(team) + "/invites", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#oiKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){
    var kc = $("#oiKeyCard"); if(kc) kc.style.display = "none";
    var invites = d && d.invites ? d.invites : [];
    var tb = $("#oiInviteListBody"); var empty = $("#oiInviteListEmpty");
    if(!invites.length){ if(tb) tb.innerHTML = ""; if(empty) empty.style.display = ""; oiMsg("oiInviteListMsg", null, "0 pending invites"); return; }
    if(empty) empty.style.display = "none";
    if(tb) tb.innerHTML = invites.map(function(inv){
      return "<tr><td style='font-size:12px'>" + escHtml(inv.id || "") + "</td>" +
        "<td style='font-size:12px'>" + escHtml(inv.role || "") + "</td>" +
        "<td style='font-size:12px; color:var(--text-3)'>" + escHtml(inv.inviter || "") + "</td>" +
        "<td style='font-size:12px; color:var(--text-3)'>" + escHtml(inv.expires_at ? new Date(inv.expires_at).toLocaleString() : "\u2014") + "</td>" +
        "<td><button class='btn small' data-oi-revoke='" + escHtml(inv.id || "") + "'>Revoke</button></td></tr>";
    }).join("");
    oiMsg("oiInviteListMsg", null, invites.length + " pending invite" + (invites.length === 1 ? "" : "s"));
  }).catch(function(err){ if(err && err.message === "needs-key") return; oiMsg("oiInviteListMsg", false, err && err.message ? err.message : "fetch failed"); });
}
function oiAccept(){
  var token = ($("#oiAcceptToken") || {value:""}).value.trim();
  var keyId = ($("#oiAcceptKeyId") || {value:""}).value.trim();
  if(!token || !keyId){ oiMsg("oiAcceptMsg", false, "token and key_id required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/invites/accept", {method:"POST", headers:headers, body: JSON.stringify({token: token, key_id: keyId})}).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#oiKeyCard"); if(kc) kc.style.display = ""; oiMsg("oiAcceptMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; var kc = $("#oiKeyCard"); if(kc) kc.style.display = "none"; oiMsg("oiAcceptMsg", true, "accepted — key " + (d.key_id || keyId) + " bound to team " + (d.team_id || "")); }).catch(function(err){ oiMsg("oiAcceptMsg", false, err && err.message ? err.message : "request failed"); });
}
if($("#oiInviteCreateBtn")){ $("#oiInviteCreateBtn").addEventListener("click", oiInviteCreate); }
if($("#oiInviteListBtn")){ $("#oiInviteListBtn").addEventListener("click", oiInviteList); }
if($("#oiAcceptBtn")){ $("#oiAcceptBtn").addEventListener("click", oiAccept); }
document.addEventListener("click", function(e){
  var b = e.target && e.target.closest ? e.target.closest("[data-oi-revoke]") : null;
  if(!b) return;
  var id = b.getAttribute("data-oi-revoke") || "";
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/invites/" + encodeURIComponent(id) + "/revoke", {method:"POST", headers:headers, body: "{}"}).then(function(r){
    if(r.ok){ oiMsg("oiInviteListMsg", true, "invite " + id + " revoked"); oiInviteList(); return; }
    return r.json().catch(function(){ return {}; }).then(function(j){ oiMsg("oiInviteListMsg", false, "HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); });
  }).catch(function(err){ oiMsg("oiInviteListMsg", false, err && err.message ? err.message : "request failed"); });
});

/* item 2: org select — POST /api/org/select, GET /api/org/selected */
function osRefresh(){
  var headers = adminGetHeaders();
  fetch("/api/org/selected", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#osKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){
    var kc = $("#osKeyCard"); if(kc) kc.style.display = "none";
    var out = $("#osSelectedOut"); var id = d && d.org_id ? d.org_id : "";
    if(out) out.textContent = id ? ("Selected org: " + id + " — the Organizations & Teams list shows only this org.") : "No org selected — the Organizations & Teams list shows every org.";
  }).catch(function(err){
    var out = $("#osSelectedOut");
    if(err && err.message === "needs-key"){ if(out) out.textContent = "Enter an admin key to read the current selection."; return; }
    if(out) out.textContent = "Could not read selection: " + (err && err.message ? err.message : "fetch failed");
  });
}
function osSelect(clear){
  var orgId = clear ? "" : ($("#osOrgId") || {value:""}).value.trim();
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/select", {method:"POST", headers:headers, body: JSON.stringify({org_id: orgId})}).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#osKeyCard"); if(kc) kc.style.display = ""; oiMsg("osMsg", false, "401/403 — an admin key and an active dashboard session are required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; var kc = $("#osKeyCard"); if(kc) kc.style.display = "none"; oiMsg("osMsg", true, d.selected ? ("selected " + d.org_id) : "selection cleared"); osRefresh(); }).catch(function(err){ oiMsg("osMsg", false, err && err.message ? err.message : "request failed"); });
}
if($("#osRefreshBtn")){ $("#osRefreshBtn").addEventListener("click", osRefresh); }
if($("#osSelectBtn")){ $("#osSelectBtn").addEventListener("click", function(){ osSelect(false); }); }
if($("#osClearBtn")){ $("#osClearBtn").addEventListener("click", function(){ osSelect(true); }); }

/* item 3: org/team edit + delete — PATCH/DELETE /api/org/{id}, /api/org/teams/{id} */
function oeOrgBody(){
  var body = {};
  var name = ($("#oeOrgName") || {value:""}).value.trim(); if(name) body.name = name;
  var budget = ($("#oeOrgBudget") || {value:""}).value.trim(); if(budget !== "") body.default_budget_usd = parseFloat(budget);
  return body;
}
function oeTeamBody(){
  var body = {};
  var name = ($("#oeTeamName") || {value:""}).value.trim(); if(name) body.name = name;
  var budget = ($("#oeTeamBudget") || {value:""}).value.trim(); if(budget !== "") body.budget_usd = parseFloat(budget);
  var models = ($("#oeTeamModels") || {value:""}).value.trim(); if(models) body.allowed_models = models.split(",").map(function(s){ return s.trim(); }).filter(function(s){ return s !== ""; });
  var strat = ($("#oeTeamStrategies") || {value:""}).value.trim(); if(strat) body.allowed_strategies = strat.split(",").map(function(s){ return s.trim(); }).filter(function(s){ return s !== ""; });
  var minEval = ($("#oeTeamMinEval") || {value:""}).value.trim(); if(minEval !== "") body.min_eval_quality = parseFloat(minEval);
  return body;
}
function oePatchOrg(){
  var id = ($("#oeOrgId") || {value:""}).value.trim();
  if(!id){ oiMsg("oeOrgMsg", false, "org id required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/" + encodeURIComponent(id), {method:"PATCH", headers:headers, body: JSON.stringify(oeOrgBody())}).then(function(r){
    if(r.status === 401 || r.status === 403){ oiMsg("oeOrgMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; oiMsg("oeOrgMsg", true, "org " + id + " updated"); }).catch(function(err){ oiMsg("oeOrgMsg", false, err && err.message ? err.message : "request failed"); });
}
function oeDeleteOrg(){
  var id = ($("#oeOrgId") || {value:""}).value.trim();
  if(!id){ oiMsg("oeOrgMsg", false, "org id required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/" + encodeURIComponent(id), {method:"DELETE", headers:headers}).then(function(r){
    if(r.status === 401 || r.status === 403){ oiMsg("oeOrgMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; oiMsg("oeOrgMsg", true, "org " + id + " deleted"); }).catch(function(err){ oiMsg("oeOrgMsg", false, (err && err.message ? err.message : "request failed") + " — an org with teams cannot be deleted"); });
}
function oePatchTeam(){
  var id = ($("#oeTeamId") || {value:""}).value.trim();
  if(!id){ oiMsg("oeTeamMsg", false, "team id required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/teams/" + encodeURIComponent(id), {method:"PATCH", headers:headers, body: JSON.stringify(oeTeamBody())}).then(function(r){
    if(r.status === 401 || r.status === 403){ oiMsg("oeTeamMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; oiMsg("oeTeamMsg", true, "team " + id + " updated"); }).catch(function(err){ oiMsg("oeTeamMsg", false, err && err.message ? err.message : "request failed"); });
}
function oeDeleteTeam(){
  var id = ($("#oeTeamId") || {value:""}).value.trim();
  if(!id){ oiMsg("oeTeamMsg", false, "team id required"); return; }
  var headers = adminHeaders(); if(!headers) return;
  fetch("/api/org/teams/" + encodeURIComponent(id), {method:"DELETE", headers:headers}).then(function(r){
    if(r.status === 401 || r.status === 403){ oiMsg("oeTeamMsg", false, "401/403 — admin key required"); return null; }
    if(!r.ok){ return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); }); }
    return r.json();
  }).then(function(d){ if(!d) return; oiMsg("oeTeamMsg", true, "team " + id + " deleted"); }).catch(function(err){ oiMsg("oeTeamMsg", false, err && err.message ? err.message : "request failed"); });
}
if($("#oeOrgUpdateBtn")){ $("#oeOrgUpdateBtn").addEventListener("click", oePatchOrg); }
if($("#oeOrgDeleteBtn")){ $("#oeOrgDeleteBtn").addEventListener("click", oeDeleteOrg); }
if($("#oeTeamUpdateBtn")){ $("#oeTeamUpdateBtn").addEventListener("click", oePatchTeam); }
if($("#oeTeamDeleteBtn")){ $("#oeTeamDeleteBtn").addEventListener("click", oeDeleteTeam); }

/* item 4: role list / remove — team + org roles */
function rlRender(roles, bodyId, emptyId, msgId, what){
  var keys = Object.keys(roles || {});
  var tb = $("#" + bodyId); var empty = $("#" + emptyId);
  if(!keys.length){ if(tb) tb.innerHTML = ""; if(empty) empty.style.display = ""; oiMsg(msgId, null, "0 roles"); return; }
  if(empty) empty.style.display = "none";
  if(tb) tb.innerHTML = keys.map(function(m){
    return "<tr><td style='font-size:12px'>" + escHtml(m) + "</td>" +
      "<td style='font-size:12px; font-weight:600'>" + escHtml(roles[m]) + "</td>" +
      "<td><button class='btn small' data-rl-remove-" + what + "='" + escHtml(m) + "'>Remove</button></td></tr>";
  }).join("");
  oiMsg(msgId, null, keys.length + " role" + (keys.length === 1 ? "" : "s"));
}
function rlLoadTeam(){
  var id = ($("#rlTeamId") || {value:""}).value.trim();
  if(!id){ oiMsg("rlTeamMsg", false, "team id required"); return; }
  var headers = adminGetHeaders();
  fetch("/api/org/teams/" + encodeURIComponent(id) + "/roles", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#rlKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){ var kc = $("#rlKeyCard"); if(kc) kc.style.display = "none"; rlRender(d && d.roles, "rlTeamRolesBody", "rlTeamRolesEmpty", "rlTeamMsg", "team"); }).catch(function(err){ if(err && err.message === "needs-key") return; oiMsg("rlTeamMsg", false, err && err.message ? err.message : "fetch failed"); });
}
function rlLoadOrg(){
  var id = ($("#rlOrgId") || {value:""}).value.trim();
  if(!id){ oiMsg("rlOrgMsg", false, "org id required"); return; }
  var headers = adminGetHeaders();
  fetch("/api/org/" + encodeURIComponent(id) + "/roles", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#rlKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){ var kc = $("#rlKeyCard"); if(kc) kc.style.display = "none"; rlRender(d && d.roles, "rlOrgRolesBody", "rlOrgRolesEmpty", "rlOrgMsg", "org"); }).catch(function(err){ if(err && err.message === "needs-key") return; oiMsg("rlOrgMsg", false, err && err.message ? err.message : "fetch failed"); });
}
if($("#rlTeamListBtn")){ $("#rlTeamListBtn").addEventListener("click", rlLoadTeam); }
if($("#rlOrgListBtn")){ $("#rlOrgListBtn").addEventListener("click", rlLoadOrg); }
document.addEventListener("click", function(e){
  var bt = e.target && e.target.closest ? e.target.closest("[data-rl-remove-team]") : null;
  if(bt){
    var teamId = ($("#rlTeamId") || {value:""}).value.trim();
    var member = bt.getAttribute("data-rl-remove-team") || "";
    if(!teamId) return;
    var headers = adminHeaders(); if(!headers) return;
    fetch("/api/org/teams/" + encodeURIComponent(teamId) + "/roles?member=" + encodeURIComponent(member), {method:"DELETE", headers:headers}).then(function(r){
      if(r.ok){ oiMsg("rlTeamMsg", true, "removed " + member); rlLoadTeam(); return; }
      return r.json().catch(function(){ return {}; }).then(function(j){ oiMsg("rlTeamMsg", false, "HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); });
    }).catch(function(err){ oiMsg("rlTeamMsg", false, err && err.message ? err.message : "request failed"); });
    return;
  }
  var bo = e.target && e.target.closest ? e.target.closest("[data-rl-remove-org]") : null;
  if(!bo) return;
  var orgId = ($("#rlOrgId") || {value:""}).value.trim();
  var member2 = bo.getAttribute("data-rl-remove-org") || "";
  if(!orgId) return;
  var headers2 = adminHeaders(); if(!headers2) return;
  fetch("/api/org/roles/" + encodeURIComponent(orgId) + "/" + encodeURIComponent(member2), {method:"DELETE", headers:headers2}).then(function(r){
    if(r.ok){ oiMsg("rlOrgMsg", true, "removed " + member2); rlLoadOrg(); return; }
    return r.json().catch(function(){ return {}; }).then(function(j){ oiMsg("rlOrgMsg", false, "HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); });
  }).catch(function(err){ oiMsg("rlOrgMsg", false, err && err.message ? err.message : "request failed"); });
});

/* item 5: org / team analytics — eval spend is kept on its own line */
function oaLoadOrg(){
  var headers = adminGetHeaders();
  fetch("/api/org/analytics", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#oaKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){
    var kc = $("#oaKeyCard"); if(kc) kc.style.display = "none";
    var teams = d && d.teams ? d.teams : [];
    var evalTotal = 0;
    teams.forEach(function(t){ evalTotal += Number(t.eval_cost_usd || 0); });
    $("#oaOrgRequests").textContent = String(d.total_requests || 0);
    $("#oaOrgTokens").textContent = String(d.total_tokens || 0);
    $("#oaOrgMetered").textContent = "$" + Number(d.total_metered_usd || 0).toFixed(4);
    $("#oaOrgEval").textContent = "$" + evalTotal.toFixed(4);
    $("#oaOrgMeta").textContent = teams.length + " team" + (teams.length === 1 ? "" : "s") + " · eval spend is evaluation-engine only";
    var tb = $("#oaOrgTeamsBody"); var empty = $("#oaOrgTeamsEmpty");
    if(!teams.length){ if(tb) tb.innerHTML = ""; if(empty) empty.style.display = ""; return; }
    if(empty) empty.style.display = "none";
    if(tb) tb.innerHTML = teams.map(function(t){
      return "<tr><td style='font-weight:600'>" + escHtml(t.team_name || t.team_id || "") + "</td>" +
        "<td class='num'>" + String(t.request_count || 0) + "</td>" +
        "<td class='num'>" + String(t.total_tokens || 0) + "</td>" +
        "<td class='num'>$" + Number(t.metered_cost_usd || 0).toFixed(4) + "</td>" +
        "<td class='num'>$" + Number(t.eval_cost_usd || 0).toFixed(4) + "</td>" +
        "<td>" + (t.exceeded ? "over budget" : "ok") + "</td></tr>";
    }).join("");
  }).catch(function(err){ if(err && err.message === "needs-key") return; $("#oaOrgMeta").textContent = "Could not load analytics: " + (err && err.message ? err.message : "fetch failed"); });
}
function oaLoadTeam(){
  var id = ($("#oaTeamId") || {value:""}).value.trim();
  if(!id){ $("#oaTeamOut").textContent = "team id required"; return; }
  var headers = adminGetHeaders();
  fetch("/api/org/teams/" + encodeURIComponent(id) + "/analytics", headers ? {headers: headers} : undefined).then(function(r){
    if(r.status === 401 || r.status === 403){ var kc = $("#oaKeyCard"); if(kc) kc.style.display = ""; throw new Error("needs-key"); }
    if(!r.ok) throw new Error("HTTP " + r.status);
    return r.json();
  }).then(function(d){
    var kc = $("#oaKeyCard"); if(kc) kc.style.display = "none";
    $("#oaTeamOut").textContent = "Team " + (d.team_name || id) + " · status " + (d.status || "\u2014") + " · metered $" + Number(d.metered_cost_usd || 0).toFixed(4) + " · budget " + (d.max_budget_usd != null ? "$" + Number(d.max_budget_usd).toFixed(2) : "unlimited") + " · " + (d.exceeded ? "over budget" : "within budget");
    $("#oaTeamEvalLine").textContent = "Eval spend (evaluation engine only): $" + Number(d.eval_cost_usd || 0).toFixed(4);
  }).catch(function(err){ if(err && err.message === "needs-key") return; $("#oaTeamOut").textContent = "Could not load team analytics: " + (err && err.message ? err.message : "fetch failed"); });
}
if($("#oaOrgLoadBtn")){ $("#oaOrgLoadBtn").addEventListener("click", oaLoadOrg); }
if($("#oaTeamLoadBtn")){ $("#oaTeamLoadBtn").addEventListener("click", oaLoadTeam); }


function go(view){
    var target = $("#view-" + view); if(!target) return;
    /* The Auto-router section shows the last REAL routing decision:
       refresh it every time the section is opened, so it never shows
       a stale or invented decision. */
    if(view === "autorouter"){ loadAutoLast(); loadAutoFeedback(); loadAutoLearned(); loadAutoCode(); loadAutoIntent(); loadAutoSuggestions(); }
    /* Same for coalescing: real counters only, refreshed on open. */
    if(view === "coalescing"){ loadCoalescing(); }
    /* Same for concurrency: live limiter state + TFO probe. */
    if(view === "concurrency"){ loadConcurrency(); }
    /* Same for connection pools: live warm-pool state + sizing. */
    if(view === "pools"){ loadPools(); }
    /* Same for strategies: live global + per-chain strategies. */
    if(view === "strategies"){ loadStrategies(); }
    /* Same for cooldown: live mode + currently cooling targets. */
    if(view === "cooldown"){ loadCooldown(); }
    /* The Live routing card shows the live strategy: refresh its
       line whenever Overview opens, so it never shows a stale one. */
    if(view === "overview"){ loadLiveStrategy(); }
    /* Same for the Slice 3 live feeds: overview KPIs + traffic,
       model catalog, request log, usage and router keys — all real
       numbers only, refreshed on open. */
    if(view === "overview"){ loadOverview(); loadRecent(); }
    if(view === "models"){ loadModels(); loadModelsHealth(); loadCombos(); loadReadiness(); loadGroups(); loadCatalogAudit(); }
    /* Same for providers: live feed + recorded probe history,
       refreshed on open. */
    if(view === "providers"){ loadProviders(); }
    if(view === "logs"){ loadLogs(); }
    if(view === "costs"){ loadUsage(); a12btLoad(); }
    if(view === "quota"){ loadQuotaIntelligence(false); }
    if(view === "benchmark"){ loadBenchmark(); loadReleaseVerify(); loadMemstats(); loadStreaming(); loadModelLatency(); }
    /* Same for verification status: the honest proven/unproven table. */
    if(view === "verification"){ loadVerification(); }
    if(view === "keys"){ loadRouterKeys(); }
    /* Settings hosts a second global-strategy picker: load the
       strategies feed so its options exist when the section opens.
       Security lives here too now (M10-14): the guard + guardrails
       feeds and the read-only status lines refresh on open. */
    if(view === "settings"){ loadStrategies(); loadHeadless(); loadGuard(); loadGuardrails(); loadSettingsStatus(); loadModalityBridge(); }
    /* Same for MCP & CLI: live tool list + counts. */
    if(view === "mcp"){ loadMCP(); }
    /* Same for A2A: live status, task counts, skills. */
    if(view === "a2a"){ loadA2A(a2aKeyed); }
    /* Same for Cache: live per-layer stats + savings, refreshed on open. */
    if(view === "cache"){ loadCachePage(); }
    /* Same for Analytics: the four analytics feeds, refreshed on open. */
    if(view === "analytics"){ m10_15LoadAnalytics(m10_15Keyed); }
    /* Same for plugins: live registry + counts. */
    if(view === "plugins"){ loadPlugins(); }
    /* Same for combos: live CRUD list, refreshed on open. */
    if(view === "combos"){ combosViewLoad(combosViewKeyed); }
    /* Same for Resilience: live breaker/cooldown state, refreshed on open. */
    if(view === "resilience"){ m10_11LoadResilience(m10_11ResilienceKeyed); terminalCredsLoad(m10_11ResilienceKeyed); }
    /* Same for Health: live process health + readiness + benchmark, refreshed on open. */
    if(view === "health"){ m10_11LoadHealth(); }
    /* Same for webhooks: live registration list, refreshed on open. */
    if(view === "webhooks"){ m10_12LoadWebhooks(m10_12Keyed); }
    /* Same for Batch: the read-only job list, refreshed on open. */
    if(view === "batch"){ m10_16LoadBatch(m10_16BatchKeyed); }
    /* Same for Responses: identifiers + chains, refreshed on open. */
    if(view === "responses"){ m10_16LoadResponses(); }
    /* Same for Eval Schedules: one loader loads the schedules, the
       run feed AND the A12 suites/comparisons/trends (see
       evalSchedLoadAll) — never two loaders on the same view. */
    /* Same for Audit: the live audit feed, refreshed on open. */
    if(view === "audit"){ m10_9LoadAudit(m10_9Keyed); }
    /* Same for Organizations & Teams: live orgs + teams from /api/org. */
    if(view === "org-teams"){ orgTeamsLoad(); }
    /* A9.1.1: the dedicated Guardrails view reads the live guardrails feed
       on open (the same feed the Settings → Security section reads). */
    if(view === "guardrails"){ gvLoadGuardrails(false); }
    /* A9.2: Organization / Team actions — reachable from the nav button and
       from each org row's Manage action. The forms are typed inputs, so
       opening the view runs no loader and never consumes a typed key. */
    if(view === "org-actions"){ /* forms only; nothing to preload */ }
    /* A9.4 items 6/7/10: operator accounts (admin-scoped), translators and
       the price book (both auth-exempt live feeds) refresh when they open. */
    if(view === "operators"){ opLoad(false); }
    if(view === "translators"){ loadTranslators(); }
    if(view === "prices"){ loadPrices(); }
    /* A9.4 item 8: compression savings, its own view (not an Overview
       summary line), read live from GET /api/analytics/compression. */
    if(view === "compression"){ loadCompressionAnalytics(false); }
    /* Same for Evaluation Schedules: live schedules + global run feed,
       refreshed on open (P3-B dashboard wiring). */
    if(view === "eval-schedules"){ evalSchedLoadAll(evalSchedKeyed); }
    /* Nav, breadcrumb and mobile sidebar respond instantly so the click
       feels acknowledged; only the content cross-fades. Any section
       added later just needs a .view, a data-view item and a title. */
    $$("#mainNav .nav-item[data-view]").forEach(function(n){ n.classList.toggle("active", n.getAttribute("data-view") === view); });
    var crumb = $("#crumbNow");
    crumb.textContent = titles[view] || view.charAt(0).toUpperCase() + view.slice(1);
    crumb.classList.remove("crumb-swap"); void crumb.offsetWidth; crumb.classList.add("crumb-swap");
    $("#sidebar").classList.remove("open"); $("#scrim").classList.remove("on");
    var current = $(".view.on");
    clearTimeout(viewTimer);
    if(!current || current === target){
      /* Same section (or first paint): settle instantly, no re-animation. */
      $$(".view.leaving").forEach(function(v){ v.classList.remove("leaving"); });
      if(!current){ target.classList.remove("leaving"); target.classList.add("on"); window.scrollTo(0,0); }
      return;
    }
    if(current.classList.contains("leaving")){
      /* A switch is already mid-fade: finish it instantly and move on. */
      current.classList.remove("on"); current.classList.remove("leaving");
      target.classList.remove("leaving"); target.classList.add("on");
      window.scrollTo(0,0);
      return;
    }
    /* Phase 1 — outgoing view fades and lifts away (~150ms). */
    current.classList.add("leaving");
    /* Phase 2 — incoming view eases in (see .view.on animation in CSS). */
    viewTimer = setTimeout(function(){
      current.classList.remove("on"); current.classList.remove("leaving");
      target.classList.remove("leaving"); target.classList.add("on");
      window.scrollTo(0,0);
    }, 150);
  }
    /* ---------- Evaluation Schedules (P3-B) ----------
     Live schedule list from GET /api/eval/schedules; global run feed
     from GET /api/eval/runs; per-schedule trends from
     GET /api/eval/schedules/{id}/trends. Create/pause/resume/delete and
     run-now are real mutations against the live API (admin key). Every
     number shown is a value the server returned; an empty or unknown
     figure renders as an honest dash, never a fabricated zero. */
  var evalSchedKeyed = false;
  var evalSchedCurrent = [];
  var evalSchedSelected = null;
  function evalSchedSetError(msg){
    var card = $("#evalSchedErrorCard"), el = $("#evalSchedError");
    if(!card || !el) return;
    if(msg){ el.textContent = msg; card.style.display = "block"; }
    else { el.textContent = ""; card.style.display = "none"; }
  }
  function evalSchedHeaders(){
    var headers = adminHeaders();
    if(!headers) return null;
    return headers;
  }
  function evalSchedFetchJSON(path, opts){
    return fetch(path, opts).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; })
        .catch(function(){ return {ok: r.ok, status: r.status, body: null}; });
    });
  }
  function evalSchedLoadAll(useKey){
    /* EVERY feed on this view is admin-scoped (schedules, runs, and
       the A12 suites/comparisons/trends), so this is the view's ONE
       loader: a keyed load reads the key ONCE (adminHeaders clears
       the field after each use) and sends the same headers to all of
       them; an unkeyed load sends the key when the sidebar field
       holds one (adminGetHeaders) and lets the server decide. There
       is no second loader wired to the same buttons. */
    var headers = null;
    if(useKey){ headers = evalSchedHeaders(); if(!headers) return; }
    else { headers = adminGetHeaders(); }
    var opts = headers ? {headers: headers} : undefined;
    evalSchedLoadRuns(opts);
    evalSchedLoadSchedulesWith(headers);
    a12EvalLoadWith(opts);
  }
  function evalSchedLoadRuns(opts){
    evalSchedFetchJSON("/api/eval/runs?limit=100", opts).then(function(res){
      if(res.status === 401 || res.status === 403){
        var kc = $("#evalSchedKeyCard"); if(kc) kc.style.display = "block";
        return;
      }
      if(res.ok && Array.isArray(res.body)){
        evalSchedRenderRuns(res.body);
      } else if(res.ok){
        evalSchedRenderRuns([]);
      }
    }).catch(function(){ evalSchedSetError("Could not load run history: the server did not answer."); });
  }
  function evalSchedLoadSchedules(useKey){
    var headers = null;
    if(useKey){ headers = evalSchedHeaders(); if(!headers) return; }
    evalSchedLoadSchedulesWith(headers);
  }
  function evalSchedLoadSchedulesWith(headers){
    var opts = headers ? {headers: headers} : undefined;
    evalSchedFetchJSON("/api/eval/schedules", opts).then(function(res){
      if(res.status === 401 || res.status === 403){
        var kc = $("#evalSchedKeyCard"); if(kc) kc.style.display = "block";
        evalSchedSetError("Evaluation schedules need an admin-scoped gateway key — type it in the sidebar Operator key field.");
        return;
      }
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        evalSchedSetError("Could not load schedules: " + msg);
        return;
      }
      evalSchedKeyed = !!headers;
      evalSchedSetError(null);
      evalSchedRenderSchedules(Array.isArray(res.body) ? res.body : []);
    }).catch(function(){ evalSchedSetError("Could not load schedules: the server did not answer."); });
  }
  function evalSchedFmtEvery(s){
    return s ? escHtml(String(s)) : "—";
  }
  function evalSchedFmtTime(t){
    if(!t) return "—";
    var d = new Date(t);
    if(isNaN(d.getTime())) return "—";
    return escHtml(d.toLocaleString());
  }
  function evalSchedRenderSchedules(list){
    evalSchedCurrent = Array.isArray(list) ? list : [];
    var body = $("#evalSchedBody"), count = $("#evalSchedMeta"), empty = $("#evalSchedEmpty");
    if(count) count.textContent = list.length + (list.length === 1 ? " schedule" : " schedules");
    if(empty) empty.style.display = list.length === 0 ? "block" : "none";
    if(!body) return;
    body.innerHTML = "";
    list.forEach(function(s){
      var tr = document.createElement("tr");
      var enabled = s.enabled ? '<span class="pill flat" style="color:var(--green)">Enabled</span>' : '<span class="pill flat" style="color:var(--text-3)">Paused</span>';
      var toggleLabel = s.enabled ? "Pause" : "Resume";
      tr.innerHTML =
        '<td><button class="btn small" type="button" data-eval-select="' + escHtml(s.id || "") + '">' + escHtml(s.id || "") + '</button></td>' +
        '<td class="mono" style="font-size:12.5px">' + escHtml(s.suite || "—") + '</td>' +
        '<td class="mono" style="font-size:12.5px">' + evalSchedFmtEvery(s.every) + '</td>' +
        '<td>' + enabled + '</td>' +
        '<td>' + (s.use_real_engine ? "Yes" : '<span class="sub">No</span>') + '</td>' +
        '<td class="mono" style="font-size:12.5px">' + evalSchedFmtTime(s.last_run) + '</td>' +
        '<td>' +
          '<button class="btn small" type="button" data-eval-run="' + escHtml(s.id || "") + '">Run now</button> ' +
          '<button class="btn small" type="button" data-eval-toggle="' + escHtml(s.id || "") + '" data-eval-enabled="' + (s.enabled ? "1" : "0") + '">' + toggleLabel + '</button> ' +
          '<button class="btn small danger" type="button" data-eval-delete="' + escHtml(s.id || "") + '">Delete</button>' +
        '</td>';
      body.appendChild(tr);
    });
  }
  function evalSchedRenderRuns(list){
    var body = $("#evalRunsBody"), meta = $("#evalRunMeta"), empty = $("#evalRunsEmpty");
    var runs = Array.isArray(list) ? list : [];
    var regressions = 0;
    runs.forEach(function(r){ if(r.is_regression) regressions++; });
    var regEl = $("#evalScoreRegressions"); if(regEl) regEl.textContent = String(regressions);
    if(meta) meta.textContent = runs.length + (runs.length === 1 ? " run" : " runs");
    if(empty) empty.style.display = runs.length === 0 ? "block" : "none";
    if(!body) return;
    body.innerHTML = "";
    runs.forEach(function(r){
      var tr = document.createElement("tr");
      var pr = (typeof r.pass_rate === "number") ? (Math.round(r.pass_rate * 1000) / 10) + "%" : "—";
      var tokens = (r.prompt_tokens || r.completion_tokens) ? fmtNum((r.prompt_tokens || 0) + (r.completion_tokens || 0)) : "—";
      var cost;
      if(typeof r.cost_usd === "number"){ cost = fmtCost(r.cost_usd); }
      else { cost = '<span class="sub" style="font-size:11.5px" title="' + escHtml(r.cost_note || "cost unknown") + '">unknown</span>'; }
      var failed = (Array.isArray(r.failed_cases) && r.failed_cases.length) ? escHtml(r.failed_cases.join(", ")) : "—";
      var status = r.status === "completed" ? '<span class="pill flat" style="color:var(--green)">Completed</span>'
        : (r.status === "failed" ? '<span class="pill flat" style="color:var(--red)">Failed</span>' : escHtml(r.status || "—"));
      tr.innerHTML =
        '<td class="mono" style="font-size:12px">' + escHtml(r.id || "") + '</td>' +
        '<td class="mono" style="font-size:12px">' + escHtml(r.schedule_id || "") + '</td>' +
        '<td class="mono" style="font-size:12px">' + evalSchedFmtTime(r.started_at) + '</td>' +
        '<td class="num">' + fmtNum(r.total) + '</td>' +
        '<td class="num">' + fmtNum(r.passed) + '</td>' +
        '<td class="num">' + pr + '</td>' +
        '<td class="num">' + tokens + '</td>' +
        '<td class="num">' + cost + '</td>' +
        '<td>' + status + '</td>' +
        '<td>' + (r.is_regression ? '<span class="pill flat" style="color:var(--red)">Regression</span>' : '<span class="sub">—</span>') + '</td>' +
        '<td class="mono" style="font-size:11.5px">' + failed + '</td>';
      body.appendChild(tr);
    });
  }
  function evalSchedSelect(id){
    evalSchedSelected = id || null;
    if(!evalSchedSelected){
      var m = $("#evalTrendMeta"); if(m) m.textContent = "Select a schedule to load its pass-rate trend.";
      var bars = $("#evalTrendBars"); if(bars) bars.innerHTML = "";
      var te = $("#evalTrendEmpty"); if(te) te.style.display = "block";
      return;
    }
    var headers = evalSchedHeaders();
    if(!headers){ return; } /* adminHeaders already toasted */
    evalSchedFetchJSON("/api/eval/schedules/" + encodeURIComponent(evalSchedSelected) + "/trends?limit=20", {headers: headers}).then(function(res){
      if(!res.ok){
        var te = $("#evalTrendEmpty");
        if(te){ te.style.display = "block"; te.textContent = "Could not load the trend: " + ((res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("HTTP " + res.status)); }
        return;
      }
      evalSchedRenderTrends(res.body || {});
    }).catch(function(){
      var te = $("#evalTrendEmpty"); if(te){ te.style.display = "block"; te.textContent = "Could not load the trend: the server did not answer."; }
    });
  }
  function evalSchedRenderTrends(tr){
    var bars = $("#evalTrendBars"), empty = $("#evalTrendEmpty"), meta = $("#evalTrendMeta");
    var points = Array.isArray(tr.points) ? tr.points : [];
    var prEl = $("#evalScorePassRate"), prNote = $("#evalScorePassRateNote");
    if(typeof tr.latest_pass_rate === "number" && tr.completed_runs > 0){
      if(prEl) prEl.textContent = (Math.round(tr.latest_pass_rate * 1000) / 10) + "%";
      if(prNote) prNote.textContent = "Latest of " + tr.completed_runs + " completed run(s)";
    } else {
      if(prEl) prEl.textContent = "—";
      if(prNote) prNote.textContent = "No completed runs yet";
    }
    var tv = $("#evalScoreTrend"), tn = $("#evalScoreTrendNote");
    if(tr.direction === "up" || tr.direction === "down" || tr.direction === "flat"){
      var sign = tr.delta > 0 ? "+" : "";
      var arrow = tr.direction === "up" ? "▲ " : (tr.direction === "down" ? "▼ " : "■ ");
      if(tv) tv.textContent = arrow + sign + (Math.round(tr.delta * 1000) / 10) + "%";
      if(tn) tn.textContent = "vs baseline " + (Math.round(tr.baseline_pass_rate * 1000) / 10) + "%";
    } else {
      if(tv) tv.textContent = "—";
      if(tn) tn.textContent = "Direction unknown until two completed runs";
    }
    if(meta) meta.textContent = points.length + (points.length === 1 ? " run in series" : " runs in series");
    if(!bars) return;
    bars.innerHTML = "";
    if(points.length === 0){ if(empty) empty.style.display = "block"; return; }
    if(empty) empty.style.display = "none";
    points.forEach(function(pt){
      var pct = (typeof pt.pass_rate === "number") ? Math.max(0, Math.min(1, pt.pass_rate)) : 0;
      var h = Math.round(pct * 80) + 6;
      var col = pt.is_regression ? "var(--red)" : "var(--green)";
      var bar = document.createElement("div");
      bar.title = (pt.run_id || "") + " · " + (Math.round(pct * 1000) / 10) + "%" + (pt.status ? " · " + pt.status : "");
      bar.style.cssText = "width:14px; height:" + h + "px; border-radius:4px 4px 0 0; background:" + col + "; opacity:" + (pt.status === "completed" ? "1" : "0.4") + ";";
      bars.appendChild(bar);
    });
  }
  function evalSchedCreate(){
    var errEl = $("#evalSchedFormError");
    function fail(m){ if(errEl){ errEl.textContent = m; errEl.style.display = "block"; } }
    if(errEl){ errEl.textContent = ""; errEl.style.display = "none"; }
    var id = ($("#evalSchedNewId") ? $("#evalSchedNewId").value.trim() : "");
    var every = ($("#evalSchedNewEvery") ? $("#evalSchedNewEvery").value.trim() : "");
    if(!id){ fail("Schedule ID is required."); return; }
    if(!every){ fail("Interval is required (e.g. 24h, 1h30m)."); return; }
    var headers = evalSchedHeaders();
    if(!headers) return;
    var payload = {id: id, every: every};
    var suite = ($("#evalSchedNewSuite") ? $("#evalSchedNewSuite").value.trim() : "");
    if(suite) payload.suite = suite;
    var minRuns = ($("#evalSchedNewMinRuns") ? $("#evalSchedNewMinRuns").value : "");
    if(minRuns !== "") payload.min_runs_for_baseline = parseInt(minRuns, 10);
    var drop = ($("#evalSchedNewDrop") ? $("#evalSchedNewDrop").value : "");
    if(drop !== "") payload.regression_max_pass_rate_drop = parseFloat(drop);
    if($("#evalSchedNewReal") && $("#evalSchedNewReal").checked) payload.use_real_engine = true;
    payload.enabled = true;
    evalSchedFetchJSON("/api/eval/schedules", {method: "POST", headers: headers, body: JSON.stringify(payload)}).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Create failed (HTTP " + res.status + ")");
        fail(msg);
        return;
      }
      if($("#evalSchedNewId")) $("#evalSchedNewId").value = "";
      toast("Schedule created.");
      evalSchedLoadSchedules(evalSchedKeyed);
    }).catch(function(){ fail("Create failed: the server did not answer."); });
  }
  function evalSchedToggle(id, enabled){
    var headers = evalSchedHeaders(); if(!headers) return;
    evalSchedFetchJSON("/api/eval/schedules/" + encodeURIComponent(id), {method: "PATCH", headers: headers, body: JSON.stringify({enabled: !enabled})}).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Update failed (HTTP " + res.status + ")");
        evalSchedSetError(msg); return;
      }
      toast(enabled ? "Schedule paused." : "Schedule resumed.");
      evalSchedLoadSchedules(evalSchedKeyed);
    }).catch(function(){ evalSchedSetError("Update failed: the server did not answer."); });
  }
  function evalSchedDelete(id){
    if(!window.confirm("Delete schedule \"" + id + "\"?\n\nIts recorded run history is preserved; only the schedule stops running.")) return;
    var headers = evalSchedHeaders(); if(!headers) return;
    evalSchedFetchJSON("/api/eval/schedules/" + encodeURIComponent(id), {method: "DELETE", headers: headers}).then(function(res){
      if(res.status !== 204 && !res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Delete failed (HTTP " + res.status + ")");
        evalSchedSetError(msg); return;
      }
      toast("Schedule deleted.");
      if(evalSchedSelected === id){ evalSchedSelect(null); }
      evalSchedLoadSchedules(evalSchedKeyed);
    }).catch(function(){ evalSchedSetError("Delete failed: the server did not answer."); });
  }
  function evalSchedRunNow(id){
    var headers = evalSchedHeaders(); if(!headers) return;
    toast("Running " + id + " now…");
    evalSchedFetchJSON("/api/eval/schedules/" + encodeURIComponent(id) + "/run-now", {method: "POST", headers: headers}).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Run failed (HTTP " + res.status + ")");
        evalSchedSetError(msg); return;
      }
      var run = res.body || {};
      toast("Run complete: " + (Math.round((run.pass_rate || 0) * 1000) / 10) + "% pass rate.");
      evalSchedLoadAll(evalSchedKeyed);
      evalSchedSelect(id);
    }).catch(function(){ evalSchedSetError("Run failed: the server did not answer."); });
  }
  (function evalSchedWire(){
    var refresh = $("#evalSchedRefreshBtn");
    if(refresh) refresh.addEventListener("click", function(){ evalSchedLoadAll(evalSchedKeyed); });
    var loadBtn = $("#evalSchedLoadBtn");
    if(loadBtn) loadBtn.addEventListener("click", function(){ evalSchedLoadAll(true); });
    var createBtn = $("#evalSchedCreateBtn");
    if(createBtn) createBtn.addEventListener("click", evalSchedCreate);
    var body = $("#evalSchedBody");
    if(body) body.addEventListener("click", function(e){
      var t = e.target;
      if(t.matches("[data-eval-select]")){ evalSchedSelect(t.getAttribute("data-eval-select")); return; }
      if(t.matches("[data-eval-run]")){ evalSchedRunNow(t.getAttribute("data-eval-run")); return; }
      if(t.matches("[data-eval-toggle]")){ evalSchedToggle(t.getAttribute("data-eval-toggle"), t.getAttribute("data-eval-enabled") === "1"); return; }
      if(t.matches("[data-eval-delete]")){ evalSchedDelete(t.getAttribute("data-eval-delete")); return; }
    });
  })();

    /* ---------- Budget templates (A12) ----------
     Named, reusable limit sets. GET/POST/PATCH/DELETE
     /admin/budget-templates and POST /admin/budget-templates/{id}/apply
     are the live API. Applying a template writes the key's REAL budget
     (enforced at 402). Every admin mutate goes through adminHeaders(). */
  var a12btCurrent = [];
  var a12btEditing = null;
  function a12btErr(msg){
    var el = $("#a12btError"); if(!el) return;
    if(msg){ el.textContent = msg; el.style.display = "block"; } else { el.textContent = ""; el.style.display = "none"; }
  }
  function a12btFetch(path, opts){
    return fetch(path, opts).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; })
        .catch(function(){ return {ok: r.ok, status: r.status, body: null}; });
    });
  }
  function a12btUsd(v){
    if(v == null) return '<span class="sub">—</span>';
    return '<span class="mono">$' + Number(v).toFixed(2) + '</span>';
  }
  function a12btLoad(reuse){
    /* GET /admin/budget-templates is admin-scoped: the list load sends
       the sidebar operator key when the field holds one (read once via
       adminGetHeaders and cleared — never stored), so an authed
       install loads the list instead of 401-ing into the needs-key
       message. After a save/delete the SAME headers object is reused
       (adminHeaders already cleared the field, so a fresh read would
       find it empty and wrongly show needs-key). */
    var headers = reuse || adminGetHeaders();
    var opts = headers ? {headers: headers} : undefined;
    a12btFetch("/admin/budget-templates", opts).then(function(res){
      if(res.status === 401 || res.status === 403){
        a12btErr("Budget templates need an admin-scoped gateway key — type it in the sidebar Operator key field, then Refresh.");
        return;
      }
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("HTTP " + res.status);
        a12btErr("Could not load templates: " + msg);
        return;
      }
      a12btErr(null);
      a12btRender(Array.isArray(res.body) ? res.body : []);
    }).catch(function(){ a12btErr("Could not load templates: the server did not answer."); });
  }
  function a12btRender(list){
    a12btCurrent = Array.isArray(list) ? list : [];
    var body = $("#a12btBody"), empty = $("#a12btEmpty"), meta = $("#a12btMeta");
    if(meta) meta.textContent = a12btCurrent.length + (a12btCurrent.length === 1 ? " template" : " templates") + " — applying one sets a real, enforced key budget";
    if(empty) empty.style.display = a12btCurrent.length ? "none" : "block";
    if(!body) return;
    body.innerHTML = "";
    a12btCurrent.forEach(function(t){
      var tr = document.createElement("tr");
      tr.innerHTML =
        '<td><span style="font-weight:500">' + escHtml(t.name || t.id) + '</span><br><span class="mono" style="font-size:11.5px; color:var(--text-2)">' + escHtml(t.id) + '</span></td>' +
        '<td class="num">' + a12btUsd(t.limit_usd) + '</td>' +
        '<td class="num">' + a12btUsd(t.daily_limit_usd) + '</td>' +
        '<td class="num">' + a12btUsd(t.weekly_limit_usd) + '</td>' +
        '<td class="num">' + a12btUsd(t.monthly_limit_usd) + '</td>' +
        '<td class="num">' + (t.warning_threshold != null ? (Math.round(t.warning_threshold * 100) + '%') : '—') + '</td>' +
        '<td class="mono" style="font-size:12px">' + escHtml(t.reset_interval || "daily") + ' · ' + escHtml(t.reset_time || "00:00") + '</td>' +
        '<td class="mono" style="font-size:12px">' + escHtml(t.unpriced_policy || "fail_closed") + '</td>' +
        '<td><button class="btn small" type="button" data-a12bt-edit="' + escHtml(t.id) + '">Edit</button> ' +
        '<button class="btn small danger" type="button" data-a12bt-del="' + escHtml(t.id) + '">Delete</button></td>';
      body.appendChild(tr);
    });
    // populate the apply-template select
    var applySel = $("#a12btApplyTemplate");
    if(applySel){
      var cur = applySel.value;
      applySel.innerHTML = "";
      a12btCurrent.forEach(function(t){
        var o = document.createElement("option"); o.value = t.id; o.textContent = (t.name ? t.name + " — " : "") + t.id; applySel.appendChild(o);
      });
      if(cur && a12btCurrent.some(function(t){ return t.id === cur; })) applySel.value = cur;
    }
    a12btLoadKeys();
  }
  function a12btLoadKeys(){
    var sel = $("#a12btApplyKey"); if(!sel) return;
    fetch("/dashboard/key-budgets").then(function(r){ return r.json(); }).then(function(d){
      var rows = (d && d.budgets) || [];
      var cur = sel.value; sel.innerHTML = "";
      rows.forEach(function(b){
        var o = document.createElement("option");
        o.value = b.key_id; o.textContent = (b.name ? b.name + " — " : "") + b.key_id;
        sel.appendChild(o);
      });
      if(cur && rows.some(function(b){ return b.key_id === cur; })) sel.value = cur;
    }).catch(function(){ /* keep whatever options exist */ });
  }
  function a12btNum(id){
    var el = $(id); if(!el) return null;
    var v = el.value.trim(); if(v === "") return null;
    var n = parseFloat(v); return isNaN(n) ? null : n;
  }
  function a12btSave(){
    a12btErr(null);
    var id = ($("#a12btId") ? $("#a12btId").value.trim() : "");
    var name = ($("#a12btName") ? $("#a12btName").value.trim() : "");
    if(!id){ a12btErr("Template ID is required."); return; }
    if(!name){ a12btErr("Template name is required."); return; }
    var payload = { id: id, name: name };
    var limit = a12btNum("#a12btLimit"); payload.limit_usd = (limit == null ? 0 : limit);
    var daily = a12btNum("#a12btDaily"); if(daily != null) payload.daily_limit_usd = daily;
    var weekly = a12btNum("#a12btWeekly"); if(weekly != null) payload.weekly_limit_usd = weekly;
    var monthly = a12btNum("#a12btMonthly"); if(monthly != null) payload.monthly_limit_usd = monthly;
    var warn = a12btNum("#a12btWarn"); if(warn != null) payload.warning_threshold = warn;
    var iv = ($("#a12btInterval") ? $("#a12btInterval").value : ""); if(iv) payload.reset_interval = iv;
    var pol = ($("#a12btPolicy") ? $("#a12btPolicy").value : ""); if(pol) payload.unpriced_policy = pol;
    var headers = adminHeaders(); if(!headers) return;
    var editing = a12btEditing;
    var path = editing ? ("/admin/budget-templates/" + encodeURIComponent(editing)) : "/admin/budget-templates";
    var method = editing ? "PATCH" : "POST";
    a12btFetch(path, {method: method, headers: headers, body: JSON.stringify(payload)}).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Save failed (HTTP " + res.status + ")");
        a12btErr(msg); return;
      }
      toast(editing ? "Template updated." : "Template created.");
      a12btEditing = null;
      if($("#a12btId")) $("#a12btId").value = "";
      if($("#a12btName")) $("#a12btName").value = "";
      a12btLoad(headers);
    }).catch(function(){ a12btErr("Save failed: the server did not answer."); });
  }
  function a12btEdit(id){
    var t = null;
    a12btCurrent.forEach(function(x){ if(x.id === id) t = x; });
    if(!t) return;
    a12btEditing = id;
    if($("#a12btId")) $("#a12btId").value = t.id;
    if($("#a12btName")) $("#a12btName").value = t.name || "";
    if($("#a12btLimit")) $("#a12btLimit").value = (t.limit_usd != null ? t.limit_usd : "");
    if($("#a12btDaily")) $("#a12btDaily").value = (t.daily_limit_usd != null ? t.daily_limit_usd : "");
    if($("#a12btWeekly")) $("#a12btWeekly").value = (t.weekly_limit_usd != null ? t.weekly_limit_usd : "");
    if($("#a12btMonthly")) $("#a12btMonthly").value = (t.monthly_limit_usd != null ? t.monthly_limit_usd : "");
    if($("#a12btWarn")) $("#a12btWarn").value = (t.warning_threshold != null ? t.warning_threshold : "");
    if($("#a12btInterval")) $("#a12btInterval").value = t.reset_interval || "daily";
    if($("#a12btPolicy")) $("#a12btPolicy").value = t.unpriced_policy || "fail_closed";
    toast("Editing " + id + " — change values and Save template.");
  }
  function a12btDelete(id){
    if(!window.confirm("Delete template \"" + id + "\"?\n\nKeys it was already applied to keep their copied, enforced budget.")) return;
    var headers = adminHeaders(); if(!headers) return;
    a12btFetch("/admin/budget-templates/" + encodeURIComponent(id), {method: "DELETE", headers: headers}).then(function(res){
      if(res.status !== 204 && !res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Delete failed (HTTP " + res.status + ")");
        a12btErr(msg); return;
      }
      toast("Template deleted.");
      if(a12btEditing === id) a12btEditing = null;
      a12btLoad(headers);
    }).catch(function(){ a12btErr("Delete failed: the server did not answer."); });
  }
  function a12btApply(){
    a12btErr(null);
    var keySel = $("#a12btApplyKey"), tplSel = $("#a12btApplyTemplate");
    var keyId = keySel ? keySel.value : "";
    var tplId = tplSel ? tplSel.value : "";
    if(!keyId){ a12btErr("Pick a key to apply the template to."); return; }
    if(!tplId){ a12btErr("Pick a template to apply."); return; }
    var headers = adminHeaders(); if(!headers) return;
    a12btFetch("/admin/budget-templates/" + encodeURIComponent(tplId) + "/apply", {method: "POST", headers: headers, body: JSON.stringify({key_id: keyId})}).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Apply failed (HTTP " + res.status + ")");
        a12btErr(msg); return;
      }
      toast("Template applied to " + keyId + " — the budget is now enforced.");
      if(typeof loadKeyBudgets === "function"){ loadKeyBudgets(); }
    }).catch(function(){ a12btErr("Apply failed: the server did not answer."); });
  }
  (function a12btWire(){
    var body = $("#a12btBody");
    if(body) body.addEventListener("click", function(e){
      var t = e.target;
      if(t.matches("[data-a12bt-edit]")){ a12btEdit(t.getAttribute("data-a12bt-edit")); return; }
      if(t.matches("[data-a12bt-del]")){ a12btDelete(t.getAttribute("data-a12bt-del")); return; }
    });
  })();

  $$("#mainNav .nav-item[data-view]").forEach(function(n){
    n.addEventListener("click", function(){ go(n.getAttribute("data-view")); });
  });
  document.addEventListener("click", function(e){
    var g = e.target.closest("[data-goto]");
    if(g){ go(g.getAttribute("data-goto")); }
  });

/* ---------- Modality bridge settings (G28) ----------
   Vision / Audio / Video tabs over the live GET /dashboard/feeds/modality-bridge
   feed. Toggles PATCH /api/settings/modality with the gateway key typed in the
   card's own field — sent once with the request, never stored. */
function mbOpenTab(mod){
  $$('#mbTabs [role="tab"]').forEach(function(t){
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
  var keyEl = $("#mbKeyInput");
  var key = keyEl ? keyEl.value.trim() : "";
  fetch("/dashboard/feeds/modality-bridge", {
    headers: {"Authorization": "Bearer " + key}
  }).then(function(r){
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
/* Direct URL /dashboard/settings/modality-bridge opens Settings with the
   bridge tabs active — the route serves the same dashboard SPA. */
if(location.pathname === "/dashboard/settings/modality-bridge"){
  go("settings");
  mbOpenTab("vision");
}

  $("#hamburger").addEventListener("click", function(){ $("#sidebar").classList.add("open"); $("#scrim").classList.add("on"); });
  $("#scrim").addEventListener("click", function(){ $("#sidebar").classList.remove("open"); $("#scrim").classList.remove("on"); });

  /* ---------- Theme ---------- */
  var dark = false;
  try{ dark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches; }catch(e){}
  function applyTheme(){
    document.documentElement.setAttribute("data-theme", dark ? "dark" : "light");
    $("#themeIconSun").style.display = dark ? "none" : "";
    $("#themeIconMoon").style.display = dark ? "" : "none";
  }
  $("#themeBtn").addEventListener("click", function(){ dark = !dark; applyTheme(); });
  applyTheme();

  /* ---------- Copy ---------- */
  document.addEventListener("click", function(e){
    var c = e.target.closest("[data-copy]");
    if(!c) return;
    var text = c.getAttribute("data-copy");
    function done(){ toast("Copied to clipboard"); }
    if(navigator.clipboard && navigator.clipboard.writeText){
      navigator.clipboard.writeText(text).then(done, function(){ toast(text); });
    } else { toast(text); }
  });

  /* ---------- Data ----------
     Providers are LIVE ONLY — fetched from GET /api/providers (see
     the live feed at the bottom of this section). There is no sample
     provider list any more: invented providers, uptimes and latencies
     are not shown as if they were real. Until the feed answers,
     `providers` is empty and the Providers section renders an honest
     empty state. Each entry also carries `history` — the router's
     recorded health-probe history (uptime % over 1 h / 24 h, latency
     p50/p95, 24 hourly buckets), computed from real probes only;
     windows with no probes are null ("no data"), never an invented
     100%. */
  var providers = [];
  /* feedState: "loading" (fetch in flight), "live" (feed answered),
     "unavailable" (fetch failed — router not reachable, older binary,
     or file:// preview). */
  var feedState = "loading";

  /* Overview uptime cell: the same recorded probe history the
     Providers page charts (GET /api/providers `history`) — 24
     hourly bars plus the 24 h uptime share, reusing uptimeBarsSVG
     and fmtHistPct below (function declarations, hoisted). The
     router keeps no 30-day history, so the window is 24 h, never
     30 days. With no probes yet the cell says so instead of
     inventing bars. */
  function overviewUptimeHTML(p){
    var h = p.history;
    var buckets = (h && Array.isArray(h.buckets)) ? h.buckets : [];
    if(!h || !h.samples || buckets.length !== 24){
      return '<div class="uptime"><div class="feed-empty" style="padding:6px 0">No probes yet</div><div class="uptime-meta"><span>24 h ago</span><span>uptime unknown</span><span>now</span></div></div>';
    }
    return '<div class="uptime">' + uptimeBarsSVG(buckets) +
      '<div class="uptime-meta"><span>24 h ago</span><span>uptime ' + fmtHistPct(h.uptime_24h) + '</span><span>now</span></div></div>';
  }
  /* Provider health rows (Overview) — live providers only, each
     with its real 24 h uptime bars and p50 probe latency from the
     feed. */
  function renderHealth(){
    var host = $("#healthList"); host.innerHTML = "";
    var live = providers.filter(function(p){ return p.connected; });
    if(!live.length){
      var empty = document.createElement("div");
      empty.className = "feed-empty";
      empty.textContent = feedState === "unavailable"
        ? "Provider health unavailable — the router feed could not be reached."
        : (feedState === "loading" ? "Loading provider health…" : "No providers connected yet.");
      host.appendChild(empty);
      return;
    }
    live.forEach(function(p){
      var chip = p.healthStatus === "down"
        ? '<span class="status-chip warn"><span class="dot amber"></span> Degraded</span>'
        : (p.healthStatus === "unknown"
          ? '<span class="status-chip off"><span class="dot grey"></span> Not probed yet</span>'
          : '<span class="status-chip ok"><span class="dot green"></span> Operational</span>');
      var h = p.history || {};
      var row = document.createElement("div"); row.className = "prov-row";
      row.innerHTML =
        '<div class="prov-id"><div class="prov-logo">' + p.init + '</div><div style="min-width:0"><div class="prov-name">' + p.name + '</div><div class="prov-sub">' + p.models + ' models</div></div></div>' +
        overviewUptimeHTML(p) +
        '<div class="prov-stat"><div class="v mono">' + fmtHistMs(h.p50_ms) + '</div><div class="l">p50 latency</div></div>' +
        '<div>' + chip + '</div>';
      host.appendChild(row);
    });
  }
  renderHealth();

  /* Provider cards — live providers only, each with its verification
     badge (from GET /api/providers) and wire format. With no live
     data the grid shows an honest empty state, never sample cards. */
  function verificationLabel(v){
    switch(v){
      case "verified-from-docs": return "Verified from docs";
      case "from-reference-metadata-only": return "Reference metadata";
      default: return "Unverified";
    }
  }
  function verificationClass(v){
    switch(v){
      case "verified-from-docs": return "verified";
      case "from-reference-metadata-only": return "reference";
      default: return "unverified";
    }
  }
  function verifBadgeHTML(p){
    var v = p.verification || "unverified";
    return '<span class="verif-badge ' + verificationClass(v) + '" title="Verification: ' + v + '"><span class="dot"></span>' + verificationLabel(v) + '</span>';
  }
  /* Sidebar badge, instance count and the topbar health chip all read
     from the same live provider list — never from hard-coded numbers. */
  function updateProviderCounts(){
    var liveCount = providers.filter(function(x){ return x.connected; }).length;
    var badge = $("#provBadge"); if(badge) badge.textContent = liveCount + " of " + providers.length;
    var ipc = $("#instProvCount"); if(ipc) ipc.textContent = liveCount;
    var top = $("#topHealthChip");
    if(top){
      var down = providers.filter(function(x){ return x.connected && x.healthStatus === "down"; }).length;
      var ok = providers.filter(function(x){ return x.connected && x.healthStatus === "ok"; }).length;
      if(!providers.length){
        top.className = "status-chip off";
        top.innerHTML = '<span class="dot grey"></span> No providers connected';
      } else if(down){
        top.className = "status-chip warn";
        top.innerHTML = '<span class="dot amber"></span> ' + down + (down === 1 ? " provider degraded" : " providers degraded");
      } else if(ok){
        top.className = "status-chip ok";
        top.innerHTML = '<span class="dot green"></span> All providers healthy';
      } else {
        top.className = "status-chip off";
        top.innerHTML = '<span class="dot grey"></span> Provider health unknown';
      }
    }
  }
  /* Provider uptime/latency history — SVG-only charts from the
     recorded health probes (GET /api/providers `history`). No chart
     library, no invented data: a bucket with no probes renders as a
     short grey bar ("no data"), a window with no probes shows "—".
     History is persisted to disk in the router data dir and survives
     restarts (48 h / 2,880 samples, pruned), so a fresh router
     honestly shows "No probes yet" only until its first probes run. */
  function fmtHistMs(v){ return (v === null || v === undefined) ? "—" : Math.round(v) + " ms"; }
  function fmtHistPct(v){ return (v === null || v === undefined) ? "—" : v.toFixed(1) + "%"; }
  /* 24 hourly uptime bars: bar height = uptime share in that hour;
     green = all probes up, amber = mixed, red = all down, grey =
     no probe ran that hour. */
  function uptimeBarsSVG(buckets){
    var W = 240, H = 26, bw = 8, gap = 2, out = "";
    buckets.forEach(function(b, i){
      var x = i * (bw + gap), total = (b.up || 0) + (b.down || 0), fill, h;
      if(!total){ fill = "var(--text-3)"; h = 6; }
      else {
        var f = b.up / total;
        h = 6 + Math.round(f * (H - 6));
        fill = f >= 1 ? "var(--green-dot)" : (f <= 0 ? "var(--red-dot)" : "var(--amber-dot)");
      }
      out += '<rect x="' + x + '" y="' + (H - h) + '" width="' + bw + '" height="' + h + '" rx="2" fill="' + fill + '"' + (total ? "" : ' opacity="0.45"') + '/>';
    });
    return '<svg viewBox="0 0 ' + W + ' ' + H + '" role="img" aria-label="Hourly uptime over the last 24 hours">' + out + '</svg>';
  }
  /* Latency p50 line: one point per hour that had a successful
     probe, joined only across consecutive hours — a gap (no
     successful probe) breaks the line instead of implying a
     measurement that never happened. */
  function latencyLineSVG(buckets){
    var W = 240, H = 36, bw = 8, gap = 2, max = 0, pts = [];
    buckets.forEach(function(b, i){
      var v = (b.p50_ms === null || b.p50_ms === undefined) ? null : b.p50_ms;
      pts.push(v);
      if(v !== null && v > max) max = v;
    });
    if(!max) return '<svg viewBox="0 0 ' + W + ' ' + H + '" role="img" aria-label="No successful probes in the last 24 hours"></svg>';
    function xy(i, v){ return [i * (bw + gap) + bw / 2, 32 - (v / max) * 28]; }
    var runs = [], cur = [];
    pts.forEach(function(v, i){
      if(v === null){ if(cur.length) runs.push(cur); cur = []; }
      else cur.push([i, v]);
    });
    if(cur.length) runs.push(cur);
    var out = "";
    runs.forEach(function(run){
      out += '<polyline fill="none" stroke="var(--green-dot)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" points="' +
        run.map(function(pv){ var q = xy(pv[0], pv[1]); return q[0].toFixed(1) + "," + q[1].toFixed(1); }).join(" ") + '"/>';
      run.forEach(function(pv){
        var q = xy(pv[0], pv[1]);
        out += '<circle cx="' + q[0].toFixed(1) + '" cy="' + q[1].toFixed(1) + '" r="2.5" fill="var(--green-dot)"/>';
      });
    });
    return '<svg viewBox="0 0 ' + W + ' ' + H + '" role="img" aria-label="Hourly median probe latency over the last 24 hours">' + out + '</svg>';
  }
  function historyHTML(p){
    var h = p.history;
    if(!h || !h.samples){
      return '<div class="prov-hist"><div class="feed-empty" style="padding:2px 0">No probes yet — history appears after the first health check (the router probes every 60 s).</div></div>';
    }
    var buckets = Array.isArray(h.buckets) ? h.buckets : [];
    if(buckets.length !== 24){
      return '<div class="prov-hist"><div class="feed-empty" style="padding:2px 0">No probes yet — history appears after the first health check (the router probes every 60 s).</div></div>';
    }
    return '<div class="prov-hist">' +
      '<div class="prov-hist-head"><span>Uptime · last 24 h</span><span class="v">' + fmtHistPct(h.uptime_24h) + '</span></div>' +
      uptimeBarsSVG(buckets) +
      '<div class="prov-hist-meta"><span>24 h ago</span><span>grey = no probe that hour</span><span>now</span></div>' +
      '<div class="prov-hist-head" style="margin-top:10px"><span>Latency p50 · last 24 h</span><span class="v">' + fmtHistMs(h.p50_ms) + ' · p95 ' + fmtHistMs(h.p95_ms) + '</span></div>' +
      latencyLineSVG(buckets) +
      '<div class="prov-hist-meta"><span>1 h uptime ' + fmtHistPct(h.uptime_1h) + '</span><span>' + h.samples + ' probes kept</span></div>' +
      '</div>';
  }
  /* Multi-key pool (CHECKLIST 175-176): one row per provider key
     with its role, live status and honest per-key spend, plus the
     add-key form. Everything comes from the live /api/providers
     feed — never invented. A key with no rows yet shows "—" for
     spend (no usage yet), never a $0 that would claim it served
     for free. Status pills: Active / Cooling until HH:MM:SS /
     Reserve — held back (a reserve key is never tried while a
     preferred key can serve). */
  function fmtClock(iso){
    if(!iso) return "";
    var d = new Date(iso);
    if(isNaN(d.getTime())) return "";
    var p2 = function(n){ return (n < 10 ? "0" : "") + n; };
    return p2(d.getHours()) + ":" + p2(d.getMinutes()) + ":" + p2(d.getSeconds());
  }
  function keyStatusPill(k){
    if(k.status === "cooling") return '<span class="status-chip warn"><span class="dot amber"></span> Cooling until ' + escHtml(fmtClock(k.cooling_until)) + '</span>';
    if(k.status === "cooling-reserve") return '<span class="status-chip warn"><span class="dot amber"></span> Cooling until ' + escHtml(fmtClock(k.cooling_until)) + ' · reserve</span>';
    if(k.status === "reserve") return '<span class="status-chip off"><span class="dot grey"></span> Reserve — held back</span>';
    return '<span class="status-chip ok"><span class="dot green"></span> Active</span>';
  }
  function keysBlockHTML(p){
    var keys = p.keys || [];
    var rows = keys.map(function(k){
      var label = k.fingerprint ? k.fingerprint : k.id;
      var rolePill = '<span class="tag">' + escHtml(k.role || "preferred") + '</span>';
      var spend = k.has_spend
        ? (k.requests + ' req · ' + k.tokens + ' tok · $' + Number(k.cost_usd || 0).toFixed(4))
        : '—';
      var toggle = (k.role === "reserve")
        ? '<button class="btn small" data-key-act="prefer" data-key-id="' + escHtml(k.id) + '">Set preferred</button>'
        : '<button class="btn small" data-key-act="reserve" data-key-id="' + escHtml(k.id) + '">Set reserve</button>';
      return '<div class="key-pool-row"><span class="kid">' + escHtml(label) + '</span>' + rolePill + keyStatusPill(k) +
        '<span class="spend">' + escHtml(spend) + '</span><span class="spacer"></span>' + toggle +
        '<button class="btn small danger" data-key-act="delete" data-key-id="' + escHtml(k.id) + '">Remove key</button></div>';
    }).join("");
    var title = '<div class="prov-keys-title">API keys · ' + keys.length + ' key' + (keys.length === 1 ? '' : 's') + '</div>';
    var form = '<div class="add-key-form"><input type="password" placeholder="Add another key…" aria-label="New API key for ' + escHtml(p.name) + '" data-add-key-input /><select aria-label="Role for the new key" data-add-key-role><option value="preferred">Preferred</option><option value="reserve">Reserve</option></select><button class="btn small primary" data-key-act="add">Add key</button></div>' +
      '<div class="hint">A new key is tested live before it is stored. Gateway key is read from the Add provider form above and cleared after the request.</div>';
    return '<div class="prov-keys">' + title + rows + form + '</div>';
  }

  function renderProviders(){
    var verifiedGrid = $("#provGridVerified");
    var connectedGrid = $("#provGridConnected");
    var customGrid = $("#provGridCustom");
    var unsupportedGrid = $("#provGridUnsupported");
    [verifiedGrid, connectedGrid, customGrid, unsupportedGrid].forEach(function(g){ g.innerHTML = ""; });

    var counts = {verified: 0, connected: 0, custom: 0, unsupported: 0};

    if(!providers.length){
      [verifiedGrid, connectedGrid, customGrid, unsupportedGrid].forEach(function(g){
        var empty = document.createElement("div");
        empty.className = "card prov-empty";
        empty.innerHTML = feedState === "unavailable"
          ? "<b>Live provider feed unavailable.</b><br/>The dashboard could not reach the router at <span class=\"mono\">/api/providers</span> — check the router is running and reload this page."
          : (feedState === "loading"
            ? "<b>Loading providers…</b>"
            : "<b>No providers connected yet.</b><br/>Add one from the catalog above.");
        g.appendChild(empty);
      });
      updateSectionCounts(counts);
      return;
    }
    providers.forEach(function(p){
      var card = createProviderCard(p);
      var section = getProviderSection(p);
      var grid = getGridForSection(section);
      grid.appendChild(card);
      counts[section]++;
    });
    updateSectionCounts(counts);
  }

  function getProviderSection(p){
    if(p.catalogId && p.verification === "verified-from-docs"){
      return "verified";
    }
    if(p.connected){
      return "connected";
    }
    if(!p.catalogId || p.verification === "unverified"){
      return "custom";
    }
    return "unsupported";
  }

  function getGridForSection(section){
    switch(section){
      case "verified": return $("#provGridVerified");
      case "connected": return $("#provGridConnected");
      case "custom": return $("#provGridCustom");
      case "unsupported": return $("#provGridUnsupported");
    }
  }

  function updateSectionCounts(counts){
    $("#countVerified").textContent = counts.verified;
    $("#countConnected").textContent = counts.connected;
    $("#countCustom").textContent = counts.custom;
    $("#countUnsupported").textContent = counts.unsupported;

    var sections = [
      {grid: $("#provGridVerified"), section: $("#provSectionVerified")},
      {grid: $("#provGridConnected"), section: $("#provSectionConnected")},
      {grid: $("#provGridCustom"), section: $("#provSectionCustom")},
      {grid: $("#provGridUnsupported"), section: $("#provSectionUnsupported")},
    ];
    sections.forEach(function(s){
      if(s.grid.children.length === 0){
        s.section.style.display = "none";
      } else {
        s.section.style.display = "";
      }
    });
  }

  function createProviderCard(p){
    var card = document.createElement("div"); card.className = "card prov-card";
    var chip = p.connected
      ? (p.healthStatus === "down" ? '<span class="status-chip warn"><span class="dot amber"></span> Degraded</span>' : (p.healthStatus === "unknown" ? '<span class="status-chip off"><span class="dot grey"></span> Connected · not probed</span>' : '<span class="status-chip ok"><span class="dot green"></span> Connected</span>'))
      : '<span class="status-chip off"><span class="dot grey"></span> Not connected</span>';
    var h = p.history || {};
    var stats = p.connected
      ? '<div class="s"><div class="v">' + p.models + '</div><div class="l">Models</div></div><div class="s"><div class="v mono">' + fmtHistMs(h.p50_ms) + '</div><div class="l">p50 latency</div></div><div class="s"><div class="v">' + fmtHistPct(h.uptime_24h) + '</div><div class="l">24h uptime</div></div>'
      : '<div class="s"><div class="v">' + p.models + '</div><div class="l">Models available</div></div><div class="s"><div class="v">—</div><div class="l">p50 latency</div></div><div class="s"><div class="v">—</div><div class="l">24h uptime</div></div>';
    var hist = p.connected ? historyHTML(p) : "";
    /* Key-creation link (parity tracker Area 3): the feed's
       key_creation_url is the provider's key-management /
       signup page from the catalog — a public page, never a
       credential. Shown only when the catalog records one. */
    var keyLink = p.keyCreationUrl
      ? '<div class="key-link"><a href="' + escHtml(p.keyCreationUrl) + '" target="_blank" rel="noopener">Get API key →</a></div>'
      : "";
    var actions = p.connected
      ? '<button class="btn small" data-act="test">Test connection</button><button class="btn small" data-act="manage">Manage key</button><button class="btn small danger" data-act="remove">Remove</button>'
      : '<button class="btn small primary" data-act="connect">Connect</button><button class="btn small danger" data-act="remove">Remove</button>';
    var card = document.createElement("div"); card.className = "card prov-card";
    card.innerHTML =
      '<div class="prov-card-top"><div class="prov-logo">' + p.init + '</div><div style="min-width:0"><h3>' + p.name + '</h3><div class="desc">' + p.desc + '</div></div>' + chip + '</div>' +
      '<div class="verif-row">' + verifBadgeHTML(p) + '<span class="tag">' + p.wire + ' wire</span></div>' +
      (p.keyCreationUrl ? '<div class="key-link"><a href="' + escHtml(p.keyCreationUrl) + '" target="_blank" rel="noopener">Get API key →</a></div>' : "") +
      '<div class="prov-stats">' + stats + '</div>' +
      (p.connected ? historyHTML(p) : "") +
      keysBlockHTML(p) +
      '<div class="connect-box"><input type="password" placeholder="Paste a replacement key…" aria-label="API key for ' + p.name + '" /><div class="hint">Stored encrypted on this machine only.</div></div>' +
      '<div class="prov-actions">' + actions + '</div>';
    card.querySelectorAll("[data-act]").forEach(function(b){
      b.addEventListener("click", function(ev){
        ev.preventDefault();
        var act = b.getAttribute("data-act");
        var box = card.querySelector(".connect-box");
        if(act === "connect"){
          var gwKey = $("#addProvGwKey").value.trim();
          if(!gwKey){ toast("Paste your gateway key in the Add provider form first — connecting a provider needs gateway-key auth."); return; }
          b.textContent = "Connecting…"; b.disabled = true;
          fetch("/api/providers/" + encodeURIComponent(p.id) + "/enabled", {
            method: "POST",
            headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
            body: JSON.stringify({enabled: true})
          }).then(function(r){
            return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
          }).then(function(res){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = "Connect";
            if(!res.ok){
              var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
              toast(msg);
              return;
            }
            var d = res.body || {};
            toast(d.routing_live ? ("Connected " + p.name + " — it routes now") : ("Connected " + p.name + " — " + (d.routing_note || "restart the router to route through it")));
            loadProviders();
            loadModels();
          }).catch(function(err){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = "Connect";
            toast("Request failed: " + err.message);
          });
        }
        if(act === "test"){
          b.textContent = "Testing…";
          fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
            b.textContent = "Test connection";
            var found = null;
            (d.providers || []).forEach(function(x){ if(x.id === p.id) found = x; });
            if(!found){ toast(p.name + " · no longer configured"); return; }
            var hs = found.health_status || "unknown";
            toast(p.name + " · last probe: " + (hs === "ok" ? "healthy" : (hs === "down" ? "down" : "not probed yet")));
          }).catch(function(){
            b.textContent = "Test connection";
            toast("Couldn't reach the router to test " + p.name);
          });
        }
        if(act === "manage"){ card.querySelector(".connect-box").classList.add("open"); card.querySelector(".connect-box input").value = ""; card.querySelector(".connect-box input").focus(); toast("Paste a new key to rotate it"); }
        if(act === "remove"){
          var phrase = "DELETE " + p.id;
          if(!confirm("Remove " + p.name + "?\n\nThis deletes it from the config file, drops it from the live router and the auto-router tiers, and prunes its probe history. Models served by another provider stay.")) return;
          var typed = prompt("Type the confirmation phrase to remove " + p.name + ":", "");
          if(typed !== phrase){ toast("Removal cancelled — the phrase did not match " + phrase); return; }
          var gwKey = $("#addProvGwKey").value.trim();
          if(!gwKey){ toast("Paste your gateway key in the Add provider form first — removing a provider needs gateway-key auth."); return; }
          b.textContent = "Removing…"; b.disabled = true;
          fetch("/api/providers/" + encodeURIComponent(p.id), {
            method: "DELETE",
            headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
            body: JSON.stringify({confirm: typed})
          }).then(function(r){
            return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
          }).then(function(res){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = "Remove";
            if(!res.ok){
              var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
              toast(msg);
              return;
            }
            var d = res.body || {};
            var note = d.live_removed
              ? "Removed " + (d.name || p.name) + " — " + ((d.models || []).length) + " model" + (((d.models || []).length) === 1 ? "" : "s") + " dropped, no longer routing"
              : "Removed " + (d.name || p.name) + " — " + (d.note || "restart the router to fully drop it");
            toast(note);
            loadProviders();
            loadModels();
          }).catch(function(err){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = "Remove";
            toast("Request failed: " + err.message);
          });
        }
      });
      var card = document.createElement("div"); card.className = "card prov-card";
      var chip = p.connected
        ? (p.healthStatus === "down" ? '<span class="status-chip warn"><span class="dot amber"></span> Degraded</span>' : (p.healthStatus === "unknown" ? '<span class="status-chip off"><span class="dot grey"></span> Connected · not probed</span>' : '<span class="status-chip ok"><span class="dot green"></span> Connected</span>'))
        : '<span class="status-chip off"><span class="dot grey"></span> Not connected</span>';
      var h = p.history || {};
      var stats = p.connected
        ? '<div class="s"><div class="v">' + p.models + '</div><div class="l">Models</div></div><div class="s"><div class="v mono">' + fmtHistMs(h.p50_ms) + '</div><div class="l">p50 latency</div></div><div class="s"><div class="v">' + fmtHistPct(h.uptime_24h) + '</div><div class="l">24h uptime</div></div>'
        : '<div class="s"><div class="v">' + p.models + '</div><div class="l">Models available</div></div><div class="s"><div class="v">—</div><div class="l">p50 latency</div></div><div class="s"><div class="v">—</div><div class="l">24h uptime</div></div>';
      var hist = p.connected ? historyHTML(p) : "";
      /* Key-creation link (parity tracker Area 3): the feed's
         key_creation_url is the provider's key-management /
         signup page from the catalog — a public page, never a
         credential. Shown only when the catalog records one. */
      var keyLink = p.keyCreationUrl
        ? '<div class="key-link"><a href="' + escHtml(p.keyCreationUrl) + '" target="_blank" rel="noopener">Get API key →</a></div>'
        : "";
      var actions = p.connected
        ? '<button class="btn small" data-act="test">Test connection</button><button class="btn small" data-act="manage">Manage key</button><button class="btn small danger" data-act="remove">Remove</button>'
        : '<button class="btn small primary" data-act="connect">Connect</button><button class="btn small danger" data-act="remove">Remove</button>';
      card.innerHTML =
        '<div class="prov-card-top"><div class="prov-logo">' + p.init + '</div><div style="min-width:0"><h3>' + p.name + '</h3><div class="desc">' + p.desc + '</div></div>' + chip + '</div>' +
        '<div class="verif-row">' + verifBadgeHTML(p) + '<span class="tag">' + p.wire + ' wire</span></div>' +
        keyLink +
        '<div class="prov-stats">' + stats + '</div>' +
        hist +
        keysBlockHTML(p) +
        '<div class="connect-box"><input type="password" placeholder="Paste a replacement key…" aria-label="API key for ' + p.name + '" /><div class="hint">Stored encrypted on this machine only.</div></div>' +
        '<div class="prov-actions">' + actions + '</div>';
      card.querySelectorAll("[data-act]").forEach(function(b){
        b.addEventListener("click", function(ev){
          ev.preventDefault();
          var act = b.getAttribute("data-act");
          var box = card.querySelector(".connect-box");
          if(act === "connect"){
            /* POST /api/providers/{id}/enabled (Tier 2): the card is
               a configured-but-disabled provider; enabling flips it
               to Connected with no restart. The gateway key is read
               from the Add-provider form's password field — never
               from a plaintext prompt — and cleared after the
               request either way, mirroring Remove. On success the
               provider + model feeds refresh. */
            var gwKey = $("#addProvGwKey").value.trim();
            if(!gwKey){ toast("Paste your gateway key in the Add provider form first — connecting a provider needs gateway-key auth."); return; }
            b.textContent = "Connecting…"; b.disabled = true;
            fetch("/api/providers/" + encodeURIComponent(p.id) + "/enabled", {
              method: "POST",
              headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
              body: JSON.stringify({enabled: true})
            }).then(function(r){
              return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
            }).then(function(res){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Connect";
              if(!res.ok){
                var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
                toast(msg);
                return;
              }
              var d = res.body || {};
              toast(d.routing_live ? ("Connected " + p.name + " — it routes now") : ("Connected " + p.name + " — " + (d.routing_note || "restart the router to route through it")));
              loadProviders();
              loadModels();
            }).catch(function(err){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Connect";
              toast("Request failed: " + err.message);
            });
          }
          if(act === "test"){
            /* A real re-probe: re-read the live feed and report the
               health checker's last result — never an invented
               latency. */
            b.textContent = "Testing…";
            fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
              b.textContent = "Test connection";
              var found = null;
              (d.providers || []).forEach(function(x){ if(x.id === p.id) found = x; });
              if(!found){ toast(p.name + " · no longer configured"); return; }
              var hs = found.health_status || "unknown";
              toast(p.name + " · last probe: " + (hs === "ok" ? "healthy" : (hs === "down" ? "down" : "not probed yet")));
            }).catch(function(){
              b.textContent = "Test connection";
              toast("Couldn't reach the router to test " + p.name);
            });
          }
          if(act === "manage"){ box.classList.add("open"); box.querySelector("input").value = ""; box.querySelector("input").focus(); toast("Paste a new key to rotate it"); }
          if(act === "remove"){
            /* DELETE /api/providers/{id} (Tier 2): gateway-key auth
               plus the typed phrase "DELETE <id>", the same
               danger-zone pattern as the dashboard's other
               destructive actions. The gateway key is read from
               the Add-provider form's password field — never from
               a plaintext prompt — and cleared after the request
               either way. On success the provider + model feeds
               refresh; the server's note is shown verbatim (it
               says if a restart is still needed). */
            var phrase = "DELETE " + p.id;
            if(!confirm("Remove " + p.name + "?\n\nThis deletes it from the config file, drops it from the live router and the auto-router tiers, and prunes its probe history. Models served by another provider stay.")) return;
            var typed = prompt("Type the confirmation phrase to remove " + p.name + ":", "");
            if(typed !== phrase){ toast("Removal cancelled — the phrase did not match " + phrase); return; }
            var gwKey = $("#addProvGwKey").value.trim();
            if(!gwKey){ toast("Paste your gateway key in the Add provider form first — removing a provider needs gateway-key auth."); return; }
            b.textContent = "Removing…"; b.disabled = true;
            fetch("/api/providers/" + encodeURIComponent(p.id), {
              method: "DELETE",
              headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
              body: JSON.stringify({confirm: typed})
            }).then(function(r){
              return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
            }).then(function(res){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Remove";
              if(!res.ok){
                var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
                toast(msg);
                return;
              }
              var d = res.body || {};
              var note = d.live_removed
                ? "Removed " + (d.name || p.name) + " — " + ((d.models || []).length) + " model" + (((d.models || []).length) === 1 ? "" : "s") + " dropped, no longer routing"
                : "Removed " + (d.name || p.name) + " — " + (d.note || "restart the router to fully drop it");
              toast(note);
              loadProviders();
              loadModels();
            }).catch(function(err){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Remove";
              toast("Request failed: " + err.message);
            });
          }
        });
      });
      /* Provider-key pool actions (CHECKLIST 175-176): add a key,
         remove a key, or flip a key between preferred and reserve.
         All three are Tier 2 — the gateway key is read from the
         Add-provider form's password field (never from a plaintext
         prompt) and cleared after the request either way, mirroring
         the remove-provider pattern above. On success the provider
         feed refreshes; the server's note is shown verbatim when a
         restart is still needed to route through the change. */
      var keyReq = function(method, url, body){
        var headers = {"Authorization": "Bearer " + $("#addProvGwKey").value.trim()};
        if(body !== undefined) headers["Content-Type"] = "application/json";
        return fetch(url, {method: method, headers: headers, body: body === undefined ? undefined : JSON.stringify(body)}).then(function(r){
          return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
        });
      };
      var keyErrMsg = function(res){ return (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")"); };
      card.querySelectorAll("[data-key-act]").forEach(function(b){
        b.addEventListener("click", function(ev){
          ev.preventDefault();
          var act = b.getAttribute("data-key-act");
          var keyId = b.getAttribute("data-key-id");
          var gwKey = $("#addProvGwKey").value.trim();
          if(!gwKey){ toast("Paste your gateway key in the Add provider form first — key changes need gateway-key auth."); return; }
          if(act === "add"){
            var input = card.querySelector("[data-add-key-input]");
            var roleSel = card.querySelector("[data-add-key-role]");
            var apiKey = input ? input.value.trim() : "";
            if(!apiKey){ toast("Paste the new provider key first."); return; }
            var role = roleSel ? roleSel.value : "preferred";
            b.textContent = "Adding…"; b.disabled = true;
            keyReq("POST", "/api/providers/" + encodeURIComponent(p.id) + "/keys", {api_key: apiKey, role: role}).then(function(res){
              $("#addProvGwKey").value = "";
              if(input) input.value = "";
              b.disabled = false; b.textContent = "Add key";
              if(!res.ok){ toast(keyErrMsg(res)); return; }
              var d = res.body || {};
              toast(d.routing_live ? ("Key added to " + p.name + " — routing live") : ("Key added to " + p.name + " — " + (d.routing_note || "restart the router to route through it")));
              loadProviders();
            }).catch(function(err){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Add key";
              toast("Request failed: " + err.message);
            });
            return;
          }
          if(act === "delete"){
            if(!confirm("Remove this key from " + p.name + "?\n\nThe provider keeps routing on its other keys. The last key cannot be removed — remove the provider instead.")) return;
            b.textContent = "Removing…"; b.disabled = true;
            keyReq("DELETE", "/api/providers/" + encodeURIComponent(p.id) + "/keys/" + encodeURIComponent(keyId)).then(function(res){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Remove key";
              if(!res.ok){ toast(keyErrMsg(res)); return; }
              var d = res.body || {};
              toast(d.routing_live ? ("Key removed from " + p.name) : ("Key removed from " + p.name + " — " + (d.routing_note || "restart the router to fully drop it")));
              loadProviders();
            }).catch(function(err){
              $("#addProvGwKey").value = "";
              b.disabled = false; b.textContent = "Remove key";
              toast("Request failed: " + err.message);
            });
            return;
          }
          /* Role toggle: "prefer" makes a reserve key preferred,
             "reserve" holds a preferred key back. */
          var newRole = act === "reserve" ? "reserve" : "preferred";
          var oldLabel = b.textContent;
          b.textContent = "Saving…"; b.disabled = true;
          keyReq("POST", "/api/providers/" + encodeURIComponent(p.id) + "/keys/" + encodeURIComponent(keyId) + "/role", {role: newRole}).then(function(res){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = oldLabel;
            if(!res.ok){ toast(keyErrMsg(res)); return; }
            toast("Key is now " + newRole + " on " + p.name);
            loadProviders();
          }).catch(function(err){
            $("#addProvGwKey").value = "";
            b.disabled = false; b.textContent = oldLabel;
            toast("Request failed: " + err.message);
          });
        });
      });
      /* Enter in the "paste a replacement key" box rotates the
         provider's primary key in place (POST
         /api/providers/{id}/keys/{keyId}/rotate): same key ID and
         role, new credential — never a delete + re-add, which would
         mint a new ID and could strand the provider. Gateway-key
         auth comes from the Add-provider form, cleared after the
         request either way, mirroring the key-pool actions above. */
      var inp = card.querySelector(".connect-box input");
      if(inp){ inp.addEventListener("keydown", function(e){
        if(e.key !== "Enter") return;
        var apiKey = inp.value.trim();
        if(!apiKey){ toast("Paste the replacement key first."); return; }
        var gwKey = $("#addProvGwKey").value.trim();
        if(!gwKey){ toast("Paste your gateway key in the Add provider form first — key changes need gateway-key auth."); return; }
        var primary = null;
        (p.keys || []).forEach(function(k){ if(!primary && k.role === "preferred") primary = k; });
        if(!primary && (p.keys || []).length) primary = p.keys[0];
        if(!primary){ toast("No key to rotate on " + p.name + " yet."); return; }
        inp.disabled = true;
        keyReq("POST", "/api/providers/" + encodeURIComponent(p.id) + "/keys/" + encodeURIComponent(primary.id) + "/rotate", {api_key: apiKey}).then(function(res){
          $("#addProvGwKey").value = "";
          inp.value = "";
          inp.disabled = false;
          if(!res.ok){ toast(keyErrMsg(res)); return; }
          var d = res.body || {};
          toast(d.routing_live ? ("Key rotated on " + p.name + " — routing live") : ("Key rotated on " + p.name + " — " + (d.routing_note || "restart the router to route through it")));
          loadProviders();
        }).catch(function(err){
          $("#addProvGwKey").value = "";
          inp.disabled = false;
          toast("Request failed: " + err.message);
        });
      }); }
      grid.appendChild(card);
    });
  }
  renderProviders();

  /* Provider keys list — live providers only. No masked key values
     are invented: a connected provider shows only "stored encrypted". */
  function renderProviderKeys(){
    var host = $("#providerKeys"); host.innerHTML = "";
    if(!providers.length){
      var empty = document.createElement("div");
      empty.className = "feed-empty";
      empty.textContent = feedState === "unavailable"
        ? "Provider keys unavailable — the router feed could not be reached."
        : "No providers connected yet.";
      host.appendChild(empty);
      return;
    }
    providers.forEach(function(p){
      var row = document.createElement("div"); row.className = "key-row";
      if(p.connected){
        var note = p.healthStatus === "down" ? "Down · last probe failed" : (p.healthStatus === "unknown" ? "Not probed yet" : "Operational");
        var dot = p.healthStatus === "down" ? "red" : (p.healthStatus === "unknown" ? "grey" : "green");
        var keyCount = (p.keys || []).length;
        var keyNote = keyCount ? " · " + keyCount + " key" + (keyCount === 1 ? "" : "s") + ((p.keys || []).filter(function(k){ return k.role === "reserve"; }).length ? " (" + (p.keys || []).filter(function(k){ return k.role === "reserve"; }).length + " reserve)" : "") : "";
        row.innerHTML = '<span class="dot ' + dot + '"></span><div><div class="key-name">' + p.name + '</div><div class="key-meta">' + note + ' · ' + p.models + ' models' + keyNote + '</div></div><span class="key-val" style="margin-left:auto">stored encrypted</span><button class="btn small" data-goto="providers">Manage</button>';
      } else {
        row.innerHTML = '<span class="dot grey"></span><div><div class="key-name">' + p.name + '</div><div class="key-meta">Not connected</div></div><button class="btn small" style="margin-left:auto" data-goto="providers">Connect</button>';
      }
      host.appendChild(row);
    });
    $$("[data-goto]", host).forEach(function(b){ b.addEventListener("click", function(){ go("providers"); }); });
  }
  renderProviderKeys();

  /* ---------- Live provider feed ----------
     GET /api/providers replaces the empty provider list with the real
     configured providers (verification badge + wire format + health).
     If the endpoint is unavailable the dashboard keeps the honest
     empty state above — it never falls back to invented providers. */
  function initials(name){
    var parts = (name || "Provider").split(/[\s\-()]+/).filter(Boolean);
    var s = parts.slice(0, 2).map(function(w){ return w.charAt(0); }).join("");
    return (s || "P").toUpperCase();
  }
  function applyLiveProviders(list, vertexCache){
    if(!Array.isArray(list)) return false;
    providers = list.map(function(p){
      var health = p.health_status || "unknown";
      return {
        id: p.id, name: p.name, init: initials(p.name),
        desc: (p.wire_format || "openai") + " wire · " + p.models + " model" + (p.models === 1 ? "" : "s"),
        models: p.models,
        connected: !!p.enabled,
        verification: p.verification || "unverified",
        wire: p.wire_format || "openai",
        keyCreationUrl: p.key_creation_url || "",
        healthStatus: health,
        history: p.history || null,
        keys: p.keys || []
      };
    });
    updateProviderCounts();
    /* Vertex AI client status (CHECKLIST 277 (e), 284): providers
       on the vertex wire mint an OAuth2 token from their
       service-account JSON — the minted token is cached ~1h and
       shared across client instances for the same key, so the
       add's key test and the first chat mint once between them.
       The mint / cache-hit counts are live from this feed
       (GET /api/providers `vertex_token_cache`); zero keeps the
       honest empty state in the page. */
    var vxEl = $("#provVertexLine");
    if(vxEl){
      var vx = 0;
      for(var i = 0; i < list.length; i++){ if(list[i].wire_format === "vertex") vx++; }
      if(vx === 0){
        vxEl.textContent = "No Vertex AI providers configured — add one from the catalog.";
      } else {
        var vc = vertexCache || {};
        vxEl.textContent = "Vertex AI providers: " + vx + " — service-account JSON exchange, OAuth2 token minted per request (cached ~1h, shared per key); token cache since start: " + fmtNum(vc.mints || 0) + " mint" + ((vc.mints || 0) === 1 ? "" : "s") + ", " + fmtNum(vc.hits || 0) + " cache hit" + ((vc.hits || 0) === 1 ? "" : "s") + " across " + fmtNum(vc.keys || 0) + " key" + ((vc.keys || 0) === 1 ? "" : "s") + "; no static header is ever sent.";
      }
    }
    renderProviders(); renderHealth(); renderProviderKeys(); renderCatalogList(); renderOverviewCards();
    return true;
  }
  /* Live provider feed, refreshed on open (see go("providers")),
     every 5 s while the Providers section is open, and on the
     Refresh button. A failed fetch keeps the honest empty state —
     it never falls back to invented providers. */
  function loadProviders(){
    if(!window.fetch){ feedState = "unavailable"; renderProviders(); renderHealth(); renderProviderKeys(); return; }
    fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      feedState = "live";
      if(d && Array.isArray(d.providers)) applyLiveProviders(d.providers, d.vertex_token_cache);
      else { renderProviders(); renderHealth(); renderProviderKeys(); }
    }).catch(function(){
      feedState = "unavailable";
      renderProviders(); renderHealth(); renderProviderKeys();
    });
  }
  loadProviders();
  setInterval(function(){
    var v = $("#view-providers");
    if(v && v.classList.contains("on") && !document.hidden) loadProviders();
  }, 5000);
  var provRefreshBtn = $("#provRefreshBtn");
  if(provRefreshBtn){ provRefreshBtn.addEventListener("click", function(){ loadProviders(); toast("Providers refreshed · just now"); }); }

  /* ---------- Add provider: real POST /api/providers ----------
     The form above the grid POSTs to /api/providers (Tier 2 —
     gateway-key auth always required). The gateway key and the
     provider key are typed fresh, sent once with this request, and
     never stored in the browser — both inputs are cleared on
     success and on failure. The catalog selector is fed live from
     GET /api/catalog; ToS-grey entries are shown disabled with the
     reason, and the server refuses them again at add time. Errors
     come from the server verbatim (unknown catalog id, bad key,
     unreachable upstream, duplicate) and are shown in the form —
     never a toast that pretends the add worked. On success the
     live provider + model feeds refresh (loadProviders /
     loadModels), so the new provider appears with its verification
     badge and models. */
  var catalogEntries = [];
  function addProvShowError(msg){
    var el = $("#addProvError");
    el.textContent = msg; el.style.display = "block";
  }
  function addProvClearError(){
    var el = $("#addProvError");
    el.textContent = ""; el.style.display = "none";
  }
  function addProvCatalogEntry(id){
    for(var i = 0; i < catalogEntries.length; i++){ if(catalogEntries[i].id === id) return catalogEntries[i]; }
    return null;
  }
  function addProvSyncCatalogHint(){
    var hint = $("#addProvCatalogHint");
    var entry = addProvCatalogEntry($("#addProvCatalog").value);
    if(!entry){ hint.textContent = ""; return; }
    var text = verificationLabel(entry.verification) + ".";
    if(entry.tos_grey) text += " ToS-grey (web-cookie / subscription auth) — the provider's terms may forbid this use; acknowledging the risk is required before it can be added.";
    if(entry.templated_base_url) text += " Templated base URL — fill in the concrete base URL below.";
    else if(!entry.has_base_url) text += " No base URL on file — fill in the base URL below.";
    hint.textContent = text;
  }
  function addProvSyncMode(){
    var mode = $("#addProvMode").value;
    var catalog = mode === "catalog";
    $("#addProvCatalogField").style.display = catalog ? "" : "none";
    $("#addProvEndpointField").style.display = catalog ? "" : "none";
    $("#addProvVariantField").style.display = catalog ? "" : "none";
    $("#addProvNameField").style.display = catalog ? "none" : "";
    $("#addProvBaseUrlLabel").innerHTML = catalog
      ? 'Base URL <span style="color:var(--text-3); font-weight:500">— optional override (proxy, mirror, per-resource URL)</span>'
      : 'Base URL <span style="color:var(--text-3); font-weight:500">— required</span>';
    if(catalog) addProvSyncCatalogHint();
  }
  function loadCatalog(){
    var sel = $("#addProvCatalog");
    if(!window.fetch){ sel.innerHTML = "<option value=''>Catalog unavailable — use Custom</option>"; return; }
    fetch("/api/catalog").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      catalogEntries = (d && Array.isArray(d.providers)) ? d.providers : [];
      sel.innerHTML = "";
      if(!catalogEntries.length){
        sel.innerHTML = "<option value=''>Catalog empty — use Custom</option>";
        renderCatalogList();
        return;
      }
      catalogEntries.forEach(function(e){
        var opt = document.createElement("option");
        opt.value = e.id;
        opt.textContent = e.name + " (" + e.id + ")" +
          (e.verification === "verified-from-docs" ? " · verified" : "") +
          (e.tos_grey ? " · ToS-grey — needs risk acknowledgement" : "") +
          (!e.has_base_url ? " · no base URL on file" : "") +
          (e.templated_base_url ? " · needs base URL" : "");
        sel.appendChild(opt);
      });
      addProvSyncCatalogHint();
      renderCatalogList();
    }).catch(function(){
      sel.innerHTML = "<option value=''>Catalog unavailable — use Custom</option>";
      renderCatalogList();
    });
  }
  /* ---------- Catalog list (CHECKLIST 291) ----------
     The live catalog as a visible, searchable, addable list: one
     row per catalog entry (name + Add button), fed by
     GET /api/catalog — never hard-coded, count from the feed.
     Configured providers pin on top with live status; Add
     pre-fills the form above and focuses the key field. */
  var catalogQuery = "";
  var catalogConfiguredOnly = false;
  /* One catalog row (name + verification + status + Add/Manage),
     shared by the catalog table and the Free Tier group so both
     groups stay addable from the same live feed. */
  function catalogRowElement(e){
    var cfg = catalogConfiguredEntry(e);
    var tr = document.createElement("tr");
    var status, action;
    if(cfg){
      var st = !cfg.connected ? "Not connected"
        : cfg.healthStatus === "down" ? "Degraded"
        : cfg.healthStatus === "unknown" ? "Connected · not probed" : "Connected";
      var cls = cfg.healthStatus === "down" ? "warn" : (cfg.healthStatus === "unknown" || !cfg.connected ? "off" : "ok");
      status = '<span class="status-chip ' + cls + '">' + st + '</span>';
      action = '<button class="btn small" data-catalog-manage="' + escHtml(e.id) + '">Manage</button>';
    } else if(e.tos_grey){
      status = '<span class="status-chip off">ToS-grey</span>';
      action = '<button class="btn small" data-catalog-add="' + escHtml(e.id) + '" title="ToS-grey — acknowledging the ToS risk is required before this can be added">Add</button>';
    } else {
      status = '<span class="status-chip off">Not added</span>';
      action = '<button class="btn small primary" data-catalog-add="' + escHtml(e.id) + '">Add</button>';
    }
    tr.innerHTML = '<td><b>' + escHtml(e.name) + '</b> <span style="color:var(--text-3)" class="mono">' + escHtml(e.id) + '</span></td><td style="color:var(--text-2)">' + escHtml(verificationLabel(e.verification)) + '</td><td>' + status + '</td><td style="text-align:right">' + action + '</td>';
    var addBtn = tr.querySelector("[data-catalog-add]");
    if(addBtn){ addBtn.addEventListener("click", function(){
      var id = addBtn.getAttribute("data-catalog-add");
      $("#addProvMode").value = "catalog";
      addProvSyncMode();
      $("#addProvCatalog").value = id;
      addProvSyncCatalogHint();
      addProvClearError();
      $("#addProviderCard").scrollIntoView({behavior: "smooth", block: "start"});
      $("#addProvKey").focus();
    }); }
    var mgBtn = tr.querySelector("[data-catalog-manage]");
    if(mgBtn){ mgBtn.addEventListener("click", function(){
      var grid = $("#provGridVerified");
      if(grid) grid.scrollIntoView({behavior: "smooth", block: "start"});
    }); }
    return tr;
  }
  function catalogGroupRowElement(label){
    var tr = document.createElement("tr");
    tr.innerHTML = '<td colspan="4" style="font-size:12px; font-weight:700; color:var(--text-2); padding:10px 0 4px">' + escHtml(label) + '</td>';
    return tr;
  }
  /* Free Tier Providers group (M10-2, Q20): entries whose feed record
     carries has_free_tier === true. The live feed GET /api/catalog
     carries that field (catalogEntryView serializes it straight from
     the catalog), so this group renders real free-tier rows — never
     invents free-tier flags. The empty state shows only when the
     catalog has no free-tier entries or the catalog fetch fails; a
     search / configured-only filter that matches nothing says so
     separately. */
  function renderFreeTierList(){
    var body = $("#freeTierListBody"); if(!body) return;
    var count = $("#freeTierCount");
    var empty = $("#freeTierEmpty");
    body.innerHTML = "";
    var q = catalogQuery.trim().toLowerCase();
    var free = catalogEntries.filter(function(e){
      if(e.has_free_tier !== true) return false;
      if(catalogConfiguredOnly && !catalogConfiguredEntry(e)) return false;
      if(q && (e.name + " " + e.id + " " + (e.alias || "")).toLowerCase().indexOf(q) === -1) return false;
      return true;
    });
    if(count) count.textContent = free.length + " free-tier provider" + (free.length === 1 ? "" : "s");
    if(empty){
      empty.style.display = free.length ? "none" : "block";
      if(!free.length) empty.textContent = (q || catalogConfiguredOnly)
        ? "No free-tier providers match the current filter."
        : "No free-tier providers — the catalog has no free-tier entries, or the catalog fetch failed.";
    }
    free.forEach(function(e){ body.appendChild(catalogRowElement(e)); });
  }
  /* Per-group "Test all" (M10-2, Q11): re-reads the live provider
     feed GET /api/providers and reports each configured provider's
     LAST probe result (health_status) — the router probes every
     60 s and there is no on-demand probe endpoint, so this never
     claims a fresh probe ran. Only configured providers can be
     probed: a catalog entry that was never added has no key to
     test, so there is a single "Test all configured" button for the
     whole catalog (the old catalog-header "Test all" was removed —
     it tested exactly the same configured set under a vaguer name).
     A down row shows the feed's last_error text when the probe left
     one, truncated to 120 characters; with no error recorded it
     falls back to the generic "Down — last probe failed". The modal
     always shows "{passed}/{total} passed" (Q21), with one row per
     provider in the group. */
  function testProvidersInGroup(group){
    var modal = $("#provTestModal"), summary = $("#provTestModalSummary"), body = $("#provTestModalBody");
        var show = function(passed, total, rowsHtml, note){
              if(!modal || !summary || !body) return;
              summary.textContent = passed + "/" + total + " passed" + (note ? " — " + note : "");
              body.innerHTML = rowsHtml;
              modal.hidden = false;
              openModalWithFocus(modal.runner || modal);
            };
    if(!window.fetch){ show(0, 0, '<div class="feed-empty">Could not reach the router to test.</div>', "fetch unavailable"); return; }
    fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var list = (d && Array.isArray(d.providers)) ? d.providers : [];
      var inGroup = list.filter(function(x){
        if(group === "free"){
          var e = addProvCatalogEntry(x.id);
          return e && e.has_free_tier === true;
        }
        return true; /* "configured": every configured provider */
      });
      var passed = 0, rows = "";
      inGroup.forEach(function(x){
        var ok = x.health_status === "ok";
        if(ok) passed++;
        var downErr = "";
        if(x.health_status === "down"){
          downErr = (x.last_error || "").trim();
          if(downErr.length > 120) downErr = downErr.slice(0, 117) + "…";
        }
        var st = x.health_status === "ok" ? "Healthy" : (x.health_status === "down" ? ("Down — last probe failed" + (downErr ? ": " + downErr : "")) : "Not probed yet");
        rows += '<div style="display:flex; justify-content:space-between; gap:12px; padding:6px 0; border-bottom:1px solid var(--ring)"><span>' + escHtml(x.name || x.id) + '</span><span style="color:var(--text-2)">' + escHtml(st) + '</span></div>';
      });
      if(!inGroup.length){
        rows = '<div class="feed-empty">No configured providers in this group yet — add one from the catalog first.</div>';
      }
      show(passed, inGroup.length, rows, "");
    }).catch(function(err){
      show(0, 0, '<div class="feed-empty">Could not reach the router to test: ' + escHtml(err.message) + '</div>', "feed unreachable");
    });
  }
  function catalogConfiguredEntry(e){
    for(var i = 0; i < providers.length; i++){
      var p = providers[i];
      if(p.id === e.id) return p;
      if(p.name && e.name && p.name.toLowerCase() === e.name.toLowerCase()) return p;
    }
    return null;
  }
  function renderCatalogList(){
    var body = $("#catalogListBody"); if(!body) return;
    var count = $("#catalogCount");
    var empty = $("#catalogEmpty");
    var unavail = $("#catalogUnavailable");
    /* Configured-only filter count (M10-2, Q19): live configured
       providers, from the same feed as the pinned rows. */
    var cc = $("#catalogConfiguredCount");
    if(cc) cc.textContent = providers.length + " configured";
    body.innerHTML = "";
    if(!catalogEntries.length){
      if(count) count.textContent = "Catalog unavailable";
      if(unavail) unavail.style.display = "block";
      if(empty) empty.style.display = "none";
      renderFreeTierList();
      return;
    }
    if(unavail) unavail.style.display = "none";
    if(count) count.textContent = fmtNum(catalogEntries.length) + " providers · live from GET /api/catalog";
    var q = catalogQuery.trim().toLowerCase();
    var pinned = [], rest = [];
    catalogEntries.forEach(function(e){
      if(q && (e.name + " " + e.id + " " + (e.alias || "")).toLowerCase().indexOf(q) === -1) return;
      if(catalogConfiguredOnly && !catalogConfiguredEntry(e)) return;
      if(catalogConfiguredEntry(e)) pinned.push(e); else rest.push(e);
    });
    var rows = pinned.concat(rest);
    if(empty) empty.style.display = rows.length ? "none" : "block";
    /* Provider groups as always-visible addable sections (M10-2,
       Q10): configured providers pinned on top under their own
       group heading, then the rest of the catalog. */
    if(pinned.length) body.appendChild(catalogGroupRowElement("Configured providers · " + pinned.length));
    pinned.forEach(function(e){ body.appendChild(catalogRowElement(e)); });
    if(rest.length) body.appendChild(catalogGroupRowElement("All providers"));
    rest.forEach(function(e){ body.appendChild(catalogRowElement(e)); });
    renderFreeTierList();
  }
  var catalogSearchEl = $("#catalogSearch");
  if(catalogSearchEl){ catalogSearchEl.addEventListener("input", function(e){ catalogQuery = e.target.value; renderCatalogList(); }); }
  var catalogFilterEl = $("#catalogConfiguredOnly");
  if(catalogFilterEl){ catalogFilterEl.addEventListener("change", function(e){ catalogConfiguredOnly = e.target.checked; renderCatalogList(); }); }
  var testAllConfiguredBtn = $("#testAllConfiguredBtn");
  if(testAllConfiguredBtn){ testAllConfiguredBtn.addEventListener("click", function(){ testProvidersInGroup("configured"); }); }
  var testAllFreeTierBtn = $("#testAllFreeTierBtn");
  if(testAllFreeTierBtn){ testAllFreeTierBtn.addEventListener("click", function(){ testProvidersInGroup("free"); }); }
  var provTestModalClose = $("#provTestModalClose");
  if(provTestModalClose){ provTestModalClose.addEventListener("click", function(){ $("#provTestModal").hidden = true; closeModalReturnFocus(provTestModalEl); }); }
  var provTestModalEl = $("#provTestModal");
  if(provTestModalEl){ provTestModalEl.addEventListener("click", function(e){ if(e.target === provTestModalEl){ provTestModalEl.hidden = true; closeModalReturnFocus(provTestModalEl); } }); }
  if(provTestModalEl){ provTestModalEl.addEventListener("keydown", function(e){ if(e.key === "Escape" && !provTestModalEl.hidden){ provTestModalEl.hidden = true; closeModalReturnFocus(provTestModalEl); } }); }
  $("#addProvMode").addEventListener("change", function(){ addProvClearError(); addProvSyncMode(); });
  $("#addProvCatalog").addEventListener("change", addProvSyncCatalogHint);
  $("#addProvSubmit").addEventListener("click", function(){
    addProvClearError();
    var btn = $("#addProvSubmit");
    var gwKey = $("#addProvGwKey").value.trim();
    if(!gwKey){ addProvShowError("Paste your gateway key — adding a provider requires gateway-key auth."); return; }
    var mode = $("#addProvMode").value;
    var catalogId = null, catalogName = null; /* set for catalog adds — the ToS risk modal names the provider */
    var body = {};
    if(mode === "catalog"){
      var id = $("#addProvCatalog").value;
      if(!id){ addProvShowError("Pick a catalog provider, or switch to Custom."); return; }
      var entry = addProvCatalogEntry(id);
      catalogId = id;
      catalogName = entry ? entry.name : id;
      body.catalog_id = id;
      var ep = $("#addProvEndpoint").value.trim(); if(ep) body.endpoint = ep;
      var va = $("#addProvVariant").value.trim(); if(va) body.variant = va;
      var override = $("#addProvBaseUrl").value.trim();
      if(override) body.base_url = override;
    } else {
      var base = $("#addProvBaseUrl").value.trim();
      if(!base){ addProvShowError("Base URL is required for a custom provider."); return; }
      body.base_url = base;
      var nm = $("#addProvName").value.trim(); if(nm) body.name = nm;
    }
    var provKey = $("#addProvKey").value;
    if(mode === "custom" && !provKey.trim()){ addProvShowError("Provider API key is required for a custom provider."); return; }
    if(provKey) body.api_key = provKey;
    btn.disabled = true; btn.textContent = "Testing key…";
    fetch("/api/providers", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify(body)
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      /* Typed secrets are cleared whatever the outcome — the
         browser never retains either key. */
      $("#addProvKey").value = "";
      $("#addProvGwKey").value = "";
      btn.disabled = false; btn.textContent = "Add provider";
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        if(res.status === 401 && msg.indexOf("gateway key") !== -1) msg += " — use the gateway key issued by `init` (shown once).";
        /* A3 item 6: the server's ToS risk-acknowledgement gate
           refused a ToS-grey provider — show the plain-words risk
           notice and offer to acknowledge, then retry the exact
           request that was refused. The gate decision is always the
           server's; the dashboard never predicts it. */
        if(res.status === 403 && msg.indexOf("ToS-grey") !== -1 && msg.indexOf("acknowledge") !== -1 && catalogId){
          tosRiskOpen({id: catalogId, name: catalogName, body: body, gwKey: gwKey}, msg);
          return;
        }
        addProvShowError(msg);
        return;
      }
      var p = res.body || {};
      var addedMsg = "Added " + (p.name || "provider") + " — " + ((p.models || []).length) + " model" + (((p.models || []).length) === 1 ? "" : "s") + ", " + (p.wire_format || "openai") + " wire";
      if(p.routing_live === false) addedMsg += " — added and saved, but restart the router to route through it";
      toast(addedMsg);
      loadProviders();
      loadModels();
    }).catch(function(err){
      $("#addProvKey").value = "";
      $("#addProvGwKey").value = "";
      btn.disabled = false; btn.textContent = "Add provider";
      addProvShowError("Request failed: " + err.message);
    });
  });
  /* ---------- ToS risk-acknowledgement modal (A3 item 6) ----------
     The server refuses a ToS-grey provider until its risk is
     acknowledged. When the add comes back with that refusal, this
     dialog states the risk in plain words, records the
     acknowledgement with the gateway key already typed in the form,
     and retries the exact request that was refused. Nothing is sent
     before the operator accepts; cancelling sends nothing. */
  var tosRiskPending = null; /* { id, name, body, gwKey } while the dialog is open */
  function tosRiskOpen(pending, serverMsg){
    tosRiskPending = pending;
    $("#tosRiskText").innerHTML = "<b>" + escHtml(pending.name) + "</b> (" + escHtml(pending.id) + ") is a web-cookie / subscription provider: connecting it means handing over your own session or subscription account, by your choice. The provider's terms of service may forbid this kind of use, and the account you connect can be suspended or banned. Nothing has been sent yet."
      + (serverMsg ? "<br/><br/><span class=\'mono\' style=\'font-size:12px\'>" + escHtml(serverMsg) + "</span>" : "");
    var dlg = $("#tosRiskDialog");
    dlg.hidden = false;
    openModalWithFocus(dlg);
  }
  function tosRiskClose(){
    var dlg = $("#tosRiskDialog");
    if(dlg && !dlg.hidden) closeModalReturnFocus(dlg);
    dlg.hidden = true;
    tosRiskPending = null;
  }
  $("#tosRiskCancelBtn").addEventListener("click", function(){
    tosRiskClose();
    addProvShowError("Add cancelled — nothing was sent; the provider was not added.");
  });
  $("#tosRiskAckBtn").addEventListener("click", function(){
    var pending = tosRiskPending;
    if(!pending){ tosRiskClose(); return; }
    var btn = $("#tosRiskAckBtn");
    btn.disabled = true;
    fetch("/api/providers/" + encodeURIComponent(pending.id) + "/risk-acknowledgement", {
      method: "POST",
      headers: {"Authorization": "Bearer " + pending.gwKey}
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      btn.disabled = false;
      if(!res.ok){
        tosRiskClose();
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Acknowledgement failed (HTTP " + res.status + ")");
        addProvShowError(msg);
        return;
      }
      tosRiskClose();
      /* The gate is open now — retry the exact request that was refused. */
      fetch("/api/providers", {
        method: "POST",
        headers: {"Content-Type": "application/json", "Authorization": "Bearer " + pending.gwKey},
        body: JSON.stringify(pending.body)
      }).then(function(r){
        return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
      }).then(function(res2){
        if(!res2.ok){
          var msg2 = (res2.body && res2.body.error && res2.body.error.message) ? res2.body.error.message : ("Request failed (HTTP " + res2.status + ")");
          addProvShowError(msg2);
          return;
        }
        var p = res2.body || {};
        var addedMsg = "Added " + (p.name || "provider") + " — " + ((p.models || []).length) + " model" + (((p.models || []).length) === 1 ? "" : "s") + ", " + (p.wire_format || "openai") + " wire";
        if(p.routing_live === false) addedMsg += " — added and saved, but restart the router to route through it";
        toast(addedMsg);
        loadProviders();
        loadModels();
      }).catch(function(err){ addProvShowError("Request failed: " + err.message); });
    }).catch(function(err){
      btn.disabled = false;
      addProvShowError("Request failed: " + err.message);
    });
  });
  loadCatalog();
  addProvSyncMode();

  /* ---------- OAuth provider connections (A3 W1) ----------
     Server-truth driven: the provider list comes from
     GET /dashboard/oauth/providers (the per-provider OAuth handler
     registry — implemented flows and the honestly-unimplemented ones
     with their reason), and the flow blocks render from each
     provider's own flow field. The gateway key is typed fresh per
     connect session and cleared when the flow completes; the routes
     never return access or refresh tokens, so nothing here can leak
     a credential into the page. */
  var oauthProvidersList = [];
  var oauthPending = null; /* code flow in flight: { id, state, verifier, redirect_uri } */
  var oauthDevice = null;  /* device flow in flight: { id, device_code } */
  function oauthShowStatus(msg, isErr){
    var el = $("#oauthConnectStatus");
    el.style.display = "block";
    el.style.color = isErr ? "var(--red)" : "var(--text-2)";
    el.textContent = msg;
  }
  function oauthErrMsg(res, fallback){
    return (res && res.body && res.body.error && res.body.error.message) ? res.body.error.message : fallback;
  }
  function oauthFetch(path, body){
    var gwKey = $("#oauthGwKey").value.trim();
    if(!gwKey){ return Promise.reject(new Error("Paste your gateway key first — the connect routes require gateway-key auth.")); }
    return fetch(path, {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify(body || {})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    });
  }
  function loadOAuthProviders(){
    fetch("/dashboard/oauth/providers").then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, body: d}; }, function(){ return {ok: r.ok, body: null}; });
    }).then(function(res){
      var sel = $("#oauthProvSelect");
      sel.innerHTML = "";
      if(!res.ok || !res.body || !res.body.providers || !res.body.providers.length){
        sel.innerHTML = '<option value="">OAuth provider feed unavailable</option>';
        $("#oauthProvHint").textContent = res.ok ? "" : "GET /dashboard/oauth/providers needs gateway-key auth — paste a key below and reload, or run without headless mode.";
        return;
      }
      oauthProvidersList = res.body.providers;
      oauthProvidersList.forEach(function(p){
        var o = document.createElement("option");
        o.value = p.implemented ? p.id : "";
        if(!p.implemented){ o.disabled = true; }
        o.textContent = p.implemented
          ? (p.name + " (" + p.id + " · " + p.flow + ")")
          : (p.name + " — unavailable: no documented OAuth flow");
        sel.appendChild(o);
      });
      oauthSyncFlow();
    }).catch(function(err){
      $("#oauthProvSelect").innerHTML = '<option value="">OAuth provider feed unavailable</option>';
      $("#oauthProvHint").textContent = "Feed error: " + err.message;
    });
  }
  function oauthSyncFlow(){
    var id = $("#oauthProvSelect").value;
    var p = oauthProvidersList.find(function(x){ return x.id === id; });
    $("#oauthCodeBlock").style.display = (p && (p.flow === "pkce" || p.flow === "browser_sign_in")) ? "block" : "none";
    $("#oauthDeviceBlock").style.display = (p && p.flow === "device_code") ? "block" : "none";
    $("#oauthImportBlock").style.display = (p && p.flow === "paste_import") ? "block" : "none";
    var hint = $("#oauthProvHint");
    if(p && !p.implemented){
      hint.textContent = p.reason;
    } else if(p && p.docs_url){
      hint.textContent = "Flow endpoints documented at: " + p.docs_url;
    } else {
      hint.textContent = "";
    }
  }
  $("#oauthProvSelect").addEventListener("change", function(){
    oauthPending = null; oauthDevice = null;
    $("#oauthDevicePanel").style.display = "none";
    $("#oauthAuthorizeLink").style.display = "none";
    $("#oauthConnectStatus").style.display = "none";
    oauthSyncFlow();
  });
  $("#oauthStartBtn").addEventListener("click", function(){
    var sel = $("#oauthProvSelect");
    var id = sel.value;
    if(!id){ oauthShowStatus("Pick an implemented OAuth provider first.", true); return; }
    var btn = this;
    btn.disabled = true;
    oauthFetch("/dashboard/oauth/providers/" + encodeURIComponent(id) + "/start",
      {redirect_uri: $("#oauthRedirectURI").value.trim()})
      .then(function(res){
        btn.disabled = false;
        if(!res.ok){ oauthShowStatus(oauthErrMsg(res, "Start failed (HTTP " + res.status + ")"), true); return; }
        oauthPending = {id: id, state: res.body.state, verifier: res.body.verifier, redirect_uri: $("#oauthRedirectURI").value.trim()};
        var link = $("#oauthAuthorizeLink");
        link.href = res.body.authorize_url;
        link.style.display = "inline-flex";
        window.open(res.body.authorize_url, "_blank", "noopener");
        oauthShowStatus("Authorization page opened — approve the request, then paste the callback code below. Keep this tab open: the verifier stays in memory until the connection completes.");
      })
      .catch(function(err){ btn.disabled = false; oauthShowStatus(err.message, true); });
  });
  $("#oauthCompleteBtn").addEventListener("click", function(){
    if(!oauthPending){ oauthShowStatus("Start the authorization flow first — the verifier is only held in memory from the start call.", true); return; }
    var code = $("#oauthCodeInput").value.trim();
    if(!code){ oauthShowStatus("Paste the callback code the provider redirected back with.", true); return; }
    var btn = this;
    btn.disabled = true;
    oauthFetch("/dashboard/oauth/providers/" + encodeURIComponent(oauthPending.id) + "/complete",
      {code: code, redirect_uri: oauthPending.redirect_uri, verifier: oauthPending.verifier})
      .then(function(res){
        btn.disabled = false;
        if(!res.ok){ oauthShowStatus(oauthErrMsg(res, "Complete failed (HTTP " + res.status + ")"), true); return; }
        $("#oauthGwKey").value = "";
        $("#oauthCodeInput").value = "";
        oauthPending = null;
        $("#oauthAuthorizeLink").style.display = "none";
        oauthShowStatus("");
        toast("Connected " + (res.body.provider || "provider") + " — requests to it now use the OAuth connection.");
        loadProviders();
      })
      .catch(function(err){ btn.disabled = false; oauthShowStatus(err.message, true); });
  });
  $("#oauthDeviceStartBtn").addEventListener("click", function(){
    var sel = $("#oauthProvSelect");
    var id = sel.value;
    if(!id){ oauthShowStatus("Pick an implemented OAuth provider first.", true); return; }
    var btn = this;
    btn.disabled = true;
    oauthFetch("/dashboard/oauth/providers/" + encodeURIComponent(id) + "/device/start")
      .then(function(res){
        btn.disabled = false;
        if(!res.ok){ oauthShowStatus(oauthErrMsg(res, "Device start failed (HTTP " + res.status + ")"), true); return; }
        oauthDevice = {id: id, device_code: res.body.device_code};
        $("#oauthDevicePanel").style.display = "block";
        var uri = $("#oauthDeviceURI");
        uri.href = res.body.verification_uri || res.body.verification_uri_complete || "#";
        uri.textContent = res.body.verification_uri || res.body.verification_uri_complete || "(no verification URI returned)";
        $("#oauthDeviceUserCode").textContent = res.body.user_code || "";
        oauthShowStatus("Device flow started — approve at the provider, then check approval.");
      })
      .catch(function(err){ btn.disabled = false; oauthShowStatus(err.message, true); });
  });
  $("#oauthDeviceCheckBtn").addEventListener("click", function(){
    if(!oauthDevice){ oauthShowStatus("Start the device flow first.", true); return; }
    var btn = this;
    btn.disabled = true;
    oauthFetch("/dashboard/oauth/providers/" + encodeURIComponent(oauthDevice.id) + "/device/complete",
      {device_code: oauthDevice.device_code})
      .then(function(res){
        btn.disabled = false;
        if(!res.ok){ oauthShowStatus(oauthErrMsg(res, "Device check failed (HTTP " + res.status + ")"), true); return; }
        if(res.body.status === "pending"){
          oauthShowStatus("Not approved yet — approve at the provider, then check again.");
          return;
        }
        $("#oauthGwKey").value = "";
        oauthDevice = null;
        $("#oauthDevicePanel").style.display = "none";
        oauthShowStatus("");
        toast("Connected " + (res.body.provider || "provider") + " via device sign-in.");
        loadProviders();
      })
      .catch(function(err){ btn.disabled = false; oauthShowStatus(err.message, true); });
  });
  $("#oauthImportBtn").addEventListener("click", function(){
    var sel = $("#oauthProvSelect");
    var id = sel.value;
    if(!id){ oauthShowStatus("Pick an import-only OAuth provider first.", true); return; }
    var blob = $("#oauthImportBlob").value;
    if(!blob.trim()){ oauthShowStatus("Paste the credential blob exported by the provider's own tooling.", true); return; }
    var btn = this;
    btn.disabled = true;
    oauthFetch("/dashboard/oauth/providers/" + encodeURIComponent(id) + "/import", {blob: blob})
      .then(function(res){
        btn.disabled = false;
        if(!res.ok){ oauthShowStatus(oauthErrMsg(res, "Import failed (HTTP " + res.status + ")"), true); return; }
        $("#oauthGwKey").value = "";
        $("#oauthImportBlob").value = "";
        oauthShowStatus("");
        toast("Imported the " + (res.body.provider || id) + " credential — requests to it now use the imported token.");
        loadProviders();
      })
      .catch(function(err){ btn.disabled = false; oauthShowStatus(err.message, true); });
  });
  loadOAuthProviders();

  /* ---------- Models: live catalog only ---------- */
  /* Every row comes from GET /dashboard/models — the registry's live
     models with best-effort context/prices (0 = unknown, shown as
     "—", never guessed) plus real per-model request counts from the
     ledger. The feed also carries context_fit: the fit-check
     decision of the most recent request (prompt estimate, reserve,
     required tokens, per-model fit verdicts), rendered as the Fit
     column and the summary under the table. There is no sample
     catalog any more, and no capability/throughput columns: the
     registry does not report them, so the table does not claim
     them. */
  var models = []; /* live rows from the feed */
  var modelHealthByKey = {}; /* "provider_id\0model_id" -> GET /v1/models/health row */
  var combos = []; /* live rows from GET /v1/combos */
  var combosState = "loading"; /* loading | live | unavailable */
  var modelsTab = "models"; /* models | combos */
  var modelQuery = "";
  var modelsState = "loading"; /* loading | live | unavailable */
  var includeDeprecated = false;
  var deprecatedHidden = 0;
  /* Catalog filters + shortlist + live refresh (CHECKLIST 200):
     filter values are sent as query parameters to
     GET /dashboard/models, which filters server-side; the
     provider/category selects are built from every row ever seen
     (knownProviders/knownCategories), so filtering never removes
     an option. A pinned row (shortlisted: true, operator config
     `shortlist`) renders first with a Shortlist badge. */
  var modelProviderFilter = "";
  var modelCategoryFilter = "";
  var modelMaxPrice = "";
  var modelMinContext = "";
  var modelShortlistOnly = false;
  var knownProviders = {}; /* provider_id -> display name, accumulated */
  var knownCategories = {}; /* category slug -> true, accumulated */
  /* contextFit is the fit-check decision of the most recent request
     that reached the pre-call fit gate (GET /dashboard/models
     carries it as context_fit) — null before any request reached
     the gate. The Fit column renders one verdict per row from its
     entries; the summary line under the table renders the
     decision itself. */
  var contextFit = null;
  /* modelsDev is the opt-in models.dev sync status carried by GET
     /dashboard/models (CHECKLIST 179) — null when the sync was
     never configured. renderModelsDevStatus states it honestly:
     off, never synced, last sync time, or failed-with-stale-data
     (last error + the last good sync it is still serving). */
  var modelsDev = null;
  function fmtSyncTime(iso){
    if(!iso) return "—";
    var d = new Date(iso);
    if(isNaN(d.getTime())) return "—";
    return d.toLocaleString("en-GB", { day:"2-digit", month:"short", hour:"2-digit", minute:"2-digit", second:"2-digit" });
  }
  function renderModelsDevStatus(){
    var el = $("#modelSyncStatus");
    if(!el) return;
    if(!modelsDev){
      el.textContent = "Live price/context sync is off — enable models_dev in the config.";
      return;
    }
    if(!modelsDev.enabled){
      el.textContent = "Live price/context sync is off — enable models_dev in the config.";
      return;
    }
    var parts = ["Live price/context sync from models.dev is on"];
    if(modelsDev.last_success_at){
      parts.push("last sync " + fmtSyncTime(modelsDev.last_success_at) + " (" + (modelsDev.prices_synced || 0) + " prices, " + (modelsDev.windows_synced || 0) + " context windows)");
    } else {
      parts.push("never synced successfully yet");
    }
    if(modelsDev.last_error){
      parts.push("last sync failed at " + fmtSyncTime(modelsDev.last_attempt_at) + ": " + modelsDev.last_error + " — showing the last good data from " + fmtSyncTime(modelsDev.last_success_at));
    }
    parts.push("operator prices and windows always win over synced values.");
    el.textContent = parts.join(" · ") + ".";
  }
  function fitLabelFor(m){
    if(!contextFit || !contextFit.checked) return "—";
    var entries = Array.isArray(contextFit.entries) ? contextFit.entries : [];
    for(var i = 0; i < entries.length; i++){
      var e = entries[i];
      if(e.provider === m.provider_id && e.model === m.id){
        if(!e.window_known) return '<span class="status-chip" title="This model reports no context window, so the fit check could not judge it — it was tried anyway.">Unknown</span>';
        return e.fits
          ? '<span class="status-chip ok"><span class="dot green"></span> Fits</span>'
          : '<span class="status-chip off" title="The last prompt needed ~' + fmtNum(contextFit.required_tokens) + ' tokens (prompt + response reserve), more than this model\'s ' + fmtNum(e.context_window) + '-token window — it was skipped before dialling.">Too small</span>';
      }
    }
    return "—";
  }
  function renderFitSummary(){
    var el = $("#modelFitSummary");
    if(!el) return;
    if(!contextFit){
      el.textContent = "No fit check yet — it appears here after the first request.";
      return;
    }
    if(!contextFit.checked){
      el.textContent = "Last fit check skipped (" + (contextFit.check_skipped_reason || "unknown reason") + ") — full chain tried.";
      return;
    }
    var chain = contextFit.chain_used === "context_fallback" ? "served via the dedicated long-context fallback chain"
      : contextFit.chain_used === "none" ? "no configured model fits — refused before any provider was called"
      : "served via the requested chain";
    el.textContent = "Last fit check (" + (contextFit.model || "—") + "): prompt ~" + fmtNum(contextFit.prompt_tokens) + " + " + fmtNum(contextFit.reserve_tokens) + " reserved → needs ~" + fmtNum(contextFit.required_tokens) + "; " + chain + ".";
  }
  function fmtCtx(n){
    if(!n || n <= 0) return "—";
    if(n >= 1000000) return (n / 1000000).toFixed(n % 1000000 ? 1 : 0).replace(/\.0$/, "") + "M";
    if(n >= 1000) return Math.round(n / 1000) + "K";
    return String(n);
  }
  function moneyPerM(v){
    /* The feed's prices are USD per 1M tokens (see
       TestDashboardModelsPairPrices: the row carries the book's
       per-1M value as-is) — displayed as-is, never multiplied:
       an earlier version multiplied by 1e6, which showed a $2/1M
       price as $2,000,000. (CHECKLIST 199-200 fix.) */
    if(!v || v <= 0) return "—";
    return "$" + (v >= 1 ? v.toFixed(2) : v.toFixed(4));
  }
  function renderModels(){
    var body = $("#modelBody"); body.innerHTML = ""; var shown = 0;
    var empty = $("#modelEmpty");
    if(modelsState === "loading"){
      $("#modelCount").textContent = "Loading live data…";
      if(empty){ empty.style.display = "none"; }
      return;
    }
    if(modelsState === "unavailable"){
      $("#modelCount").textContent = "Live model feed unavailable";
      if(empty){ empty.textContent = "Model feed unreachable — check the router and reload."; empty.style.display = "block"; }
      return;
    }
    models.forEach(function(m){
      if(modelQuery && (m.id + " " + (m.provider_name || "")).toLowerCase().indexOf(modelQuery) === -1) return;
      shown++;
      var tr = document.createElement("tr");
      var status = m.deprecated
        ? '<span class="status-chip off" title="Retired by the provider — hidden by default; requests naming it are still forwarded, never blocked.">Deprecated</span>'
        : m.enabled
        ? '<span class="status-chip ok"><span class="dot green"></span> Live</span>'
        : '<span class="status-chip off">Disabled</span>';
      var priceSource = m.price_source === "pair" ? "Pair price"
        : m.price_source === "model" ? "Model price"
        : m.price_source === "models.dev" ? '<span title="Synced from models.dev' + (m.price_synced_at ? " at " + fmtSyncTime(m.price_synced_at) : "") + ' — not an operator-set price. Operator prices always win over synced values.">models.dev</span>'
        : m.price_source === "provider" ? "Provider"
        : "—";
      var ctxCell = fmtCtx(m.context_window);
      if(m.context_window_source === "models.dev"){
        ctxCell += ' <span class="status-chip" title="Context window synced from models.dev' + (m.context_window_synced_at ? " at " + fmtSyncTime(m.context_window_synced_at) : "") + '.">synced</span>';
      }
      tr.innerHTML =
        '<td><span class="mono" style="font-size:12.5px; font-weight:500">' + escHtml(m.id) + '</span>' + (m.shortlisted ? ' <span class="status-chip ok" title="Pinned by the operator in the config shortlist — sorted first.">★ Shortlist</span>' : '') + '</td>' +
        '<td style="color:var(--text-2)">' + escHtml(m.provider_name || m.provider_id || "—") + '</td>' +
        '<td style="color:var(--text-2); font-size:12.5px">' + escHtml(m.wire_format || "—") + '</td>' +
        '<td class="num mono" style="font-size:12.5px">' + ctxCell + '</td>' +
        '<td class="num">' + moneyPerM(m.input_price_usd) + '</td><td class="num">' + moneyPerM(m.output_price_usd) + '</td>' +
        '<td style="color:var(--text-2); font-size:12.5px">' + priceSource + '</td>' +
        '<td class="num mono" style="font-size:12.5px">' + fmtNum(m.requests) + '</td>' +
        '<td>' + fitLabelFor(m) + '</td>' +
        '<td>' + healthLabelFor(m) + ' <button class="btn small" data-test-model="' + escHtml(m.id) + '" data-test-provider="' + escHtml(m.provider_id || "") + '" title="Re-check this provider&#39;s last probe result via GET /v1/models/health">Test</button></td>' +
        '<td>' + status + '</td>';
      body.appendChild(tr);
    });
    var shortlistedCount = 0;
    models.forEach(function(m){ if(m.shortlisted) shortlistedCount++; });
    $("#modelCount").textContent = shown + " shown · " + models.length + " models" + (shortlistedCount > 0 ? " · " + shortlistedCount + " shortlisted" : "") + (deprecatedHidden > 0 ? " · " + deprecatedHidden + " deprecated hidden" : "");
    var modelsTabCount = $("#modelsTabModelsCount"); if(modelsTabCount) modelsTabCount.textContent = String(models.length);
    var modelsBadge = $("#modelsBadge"); if(modelsBadge) modelsBadge.textContent = String(models.length);
    renderOverviewCards();
    if(empty){
      if(!models.length){ empty.innerHTML = 'No models yet — connect a provider first. <button class="btn small primary" data-goto="providers" style="margin-left:8px">Add a provider</button>'; empty.style.display = "block"; }
      else if(!shown){ empty.textContent = "No models match that filter. Try a different search term."; empty.style.display = "block"; }
      else empty.style.display = "none";
    }
  }
  function modelFilterQuery(){
    var q = [];
    if(includeDeprecated) q.push("include=deprecated");
    if(modelProviderFilter) q.push("provider=" + encodeURIComponent(modelProviderFilter));
    if(modelCategoryFilter) q.push("category=" + encodeURIComponent(modelCategoryFilter));
    if(modelMaxPrice !== "") q.push("max_price=" + encodeURIComponent(modelMaxPrice));
    if(modelMinContext !== "") q.push("min_context=" + encodeURIComponent(modelMinContext));
    if(modelShortlistOnly) q.push("shortlist=true");
    return q.length ? "?" + q.join("&") : "";
  }
  /* Rebuilds the provider/category selects from every row ever
     seen. The signature check means the 5 s auto-refresh does not
     rebuild (and close) a select the operator is interacting
     with, and filtering never removes an option. */
  var filterOptionsSig = "";
  function renderModelFilterOptions(){
    var sig = Object.keys(knownProviders).sort().join("|") + "#" + Object.keys(knownCategories).sort().join("|");
    if(sig === filterOptionsSig) return;
    filterOptionsSig = sig;
    var prov = $("#modelProviderFilter");
    if(prov){
      var cur = modelProviderFilter;
      var html = '<option value="">All providers</option>';
      Object.keys(knownProviders).sort().forEach(function(id){
        html += '<option value="' + escHtml(id) + '"' + (id === cur ? ' selected' : '') + '>' + escHtml(knownProviders[id]) + '</option>';
      });
      prov.innerHTML = html;
    }
    var cat = $("#modelCategoryFilter");
    if(cat){
      var curC = modelCategoryFilter;
      var htmlC = '<option value="">All categories</option>';
      Object.keys(knownCategories).sort().forEach(function(c){
        htmlC += '<option value="' + escHtml(c) + '"' + (c === curC ? ' selected' : '') + '>' + escHtml(c) + '</option>';
      });
      cat.innerHTML = htmlC;
    }
  }
  /* Catalog audit (CHECKLIST 227-228, triage line 253-254): GET /dashboard/catalog-audit
     serves the last committed audit (docs/catalog-audit-<date>.json,
     produced by `codvian-router catalog audit` against live
     models.dev + base-URL/website reachability). The card shows the
     audit date and the honest drift counts — never a live re-fetch,
     never an invented audit. When the audit embeds a committed
     triage record (d.triage), the card also shows the triage
     progress: verified-added vs still-candidate counts. Findings are capped at 5 per kind with
     a pointer to the full list in the docs file. */
  var catalogAuditLabels = {
    verified_base_unreachable: "Verified entries with an unreachable base URL",
    base_url_unreachable: "Unreachable base URLs",
    website_unreachable: "Unreachable websites",
    base_url_differs: "Base URL host differs from models.dev",
    renamed: "Renamed (same ID, different name)",
    possible_rename: "Possible renames (same name, different ID — needs a human)",
    base_url_missing_in_catalog: "No base URL in the catalog, models.dev lists one",
    base_url_path_differs: "Same host, path differs (usually the /v1 convention)",
    base_url_missing_in_modelsdev: "Base URL in the catalog, models.dev lists none",
    missing_in_catalog: "In models.dev, absent from the catalog (new-provider candidates)",
    missing_in_modelsdev: "In the catalog, absent from models.dev (not a retirement verdict)"
  };
  var catalogAuditKindOrder = ["verified_base_unreachable", "base_url_unreachable", "website_unreachable", "base_url_differs", "renamed", "possible_rename", "base_url_missing_in_catalog", "base_url_path_differs", "base_url_missing_in_modelsdev", "missing_in_catalog", "missing_in_modelsdev"];
  function loadCatalogAudit(){
    var el = $("#catalogAuditBody");
    if(!el) return;
    fetch("/dashboard/catalog-audit").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      if(!d || d.available === false){
        el.textContent = (d && d.note) ? d.note : "No catalog audit has been recorded yet — run `codvian-router catalog audit` to produce one.";
        return;
      }
      var stamp = (d.generated_at || "").slice(0, 10);
      var html = "";
      html += "<div><strong>Audited " + escHtml(fmtSyncTime(d.generated_at)) + "</strong> — " + (d.catalog ? d.catalog.total : "?") + " catalog entries vs " + (d.remote ? d.remote.providers : "?") + " models.dev providers (" + (d.remote ? d.remote.models : "?") + " models). ";
      if(d.catalog){
        html += "Verified from docs " + d.catalog.verified_from_docs + " · reference metadata only " + d.catalog.reference_only + " · unverified " + d.catalog.unverified + " · no base URL " + d.catalog.no_base_url + ".";
      }
      if(d.reachability){
        html += " Reachability: " + d.reachability.checked + " probed, " + d.reachability.reachable + " reachable, " + d.reachability.unreachable + " unreachable, " + (d.reachability.loopback_skipped || 0) + " loopback skipped.";
      }
      html += "</div>";
      var counts = d.counts_by_kind || {};
      if(d.triage){
        var tr = d.triage;
        var tc = tr.candidates || {};
        var tb = tr.base_urls || {};
        var tn = tr.renames || {};
        var tp = tr.possible_renames || {};
        var remain = counts["missing_in_catalog"];
        var tline = "Triage " + escHtml(tr.date || "") + ": " + (tc.added || 0) + " providers added (" + (tc.added_verified_from_docs || 0) + " verified from docs, " + (tc.added_reference_only || 0) + " reference-only) · " + (tb.filled || 0) + " of " + (tb.missing_before || 0) + " missing base URLs filled · " + (tn.applied || 0) + " of " + (tn.total || 0) + " renames applied · " + (tp.applied || 0) + " of " + (tp.total || 0) + " possible renames applied (ID moves) · " + (tc.rejected || 0) + " candidates rejected, " + (tc.pending || 0) + " pending, " + (tc.untouched || 0) + " untouched";
        if((tc.triaged || 0) > 0 && (tc.triaged || 0) === (tc.total || 0) && (tc.untouched || 0) === 0){
          tline += " — Triage complete: all " + tc.total + " candidates triaged";
          if(remain !== undefined) tline += " — " + remain + " findings remain in this audit (ID mismatches and plan entries, not untriaged candidates)";
        } else if(remain !== undefined) tline += " — " + remain + " candidates remain in this audit";
        tline += ". Full record: " + escHtml(tr.doc || "internal catalog triage record") + ".";
        html += '<div style="margin-top:6px">' + tline + '</div>';
      }
      var byKind = {};
      (Array.isArray(d.findings) ? d.findings : []).forEach(function(f){
        if(!byKind[f.kind]) byKind[f.kind] = [];
        byKind[f.kind].push(f);
      });
      catalogAuditKindOrder.forEach(function(kind){
        var list = byKind[kind] || [];
        if(!list.length) return;
        var label = catalogAuditLabels[kind] || kind;
        html += '<div style="margin-top:10px"><strong>' + escHtml(label) + ' — ' + list.length + '</strong></div>';
        list.slice(0, 5).forEach(function(f){
          html += '<div class="line"><span class="prov">' + escHtml(f.catalog_id || f.remote_id || "—") + '</span><span class="reason">' + escHtml(f.detail || "") + '</span></div>';
        });
        if(list.length > 5) html += '<div class="line"><span class="reason">…and ' + (list.length - 5) + ' more — full list in docs/catalog-audit-' + escHtml(stamp) + '.md</span></div>';
      });
      if(Array.isArray(d.limitations) && d.limitations.length){
        html += '<div style="margin-top:10px; font-size:12.5px; color:var(--text-3)">' + d.limitations.map(function(l){ return escHtml(l); }).join("<br>") + '</div>';
      }
      html += '<div style="margin-top:8px; font-size:12.5px; color:var(--text-3)">The audit only reports — it never edits the catalog. Fixes land separately, each with its cited source.</div>';
      el.innerHTML = html;
    }).catch(function(){
      el.textContent = "Catalog audit unavailable — the router feed could not be reached.";
    });
  }
  /* Per-model health (M10-3): GET /v1/models/health is the REAL
     test endpoint — one row per model, each model's status being
     its provider's last probe result (probe_scope "provider").
     Unprobed models report unknown, never an invented uptime.
     The per-row Test button re-fetches that provider's health
     (?provider=) and updates just that provider's rows. */
  function modelHealthKey(m){ return (m.provider_id || "") + "\u0000" + m.id; }
  function healthLabelFor(m){
    var h = modelHealthByKey[modelHealthKey(m)];
    if(!h) return '<span class="status-chip" title="Health not loaded yet — the probe ring has not been read for this provider.">Unknown</span>';
    if(h.status === "up") return '<span class="status-chip ok" title="Provider probe passed' + (h.last_probe_at ? " at " + fmtSyncTime(h.last_probe_at) : "") + (h.latency_ms != null ? " (" + h.latency_ms + " ms)" : "") + ' — provider-level probe, not a per-model probe."><span class="dot green"></span> Up' + (h.latency_ms != null ? " · " + h.latency_ms + " ms" : "") + '</span>';
    if(h.status === "down") return '<span class="status-chip warn" title="Provider probe failed' + (h.last_error ? ": " + h.last_error : "") + ' — provider-level probe, not a per-model probe."><span class="dot amber"></span> Down</span>';
    return '<span class="status-chip" title="Provider has not been probed yet — unknown, never an invented uptime.">Unknown</span>';
  }
  function loadModelsHealth(){
    fetch("/v1/models/health").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var rows = Array.isArray(d.data) ? d.data : [];
      rows.forEach(function(h){ modelHealthByKey[(h.provider_id || "") + "\u0000" + h.id] = h; });
      renderModels();
    }).catch(function(){ renderModels(); });
  }
  function testModelHealth(providerId, modelId, btn){
    if(btn) btn.disabled = true;
    fetch("/v1/models/health?provider=" + encodeURIComponent(providerId)).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var rows = Array.isArray(d.data) ? d.data : [];
      rows.forEach(function(h){ modelHealthByKey[(h.provider_id || "") + "\u0000" + h.id] = h; });
      renderModels();
      var h = modelHealthByKey[providerId + "\u0000" + modelId];
      toast(modelId + " health: " + (h ? h.status : "unknown") + " (provider probe)");
    }).catch(function(err){
      if(btn) btn.disabled = false;
      toast("Health test failed: " + err.message);
    });
  }
  /* Combos tab (M10-3, Q25): counts + rows come from the live
     GET /v1/combos feed — never hard-coded. Read-only here;
     combo CRUD belongs to the Combos view (M10-5). */
  function renderCombos(){
    var body = $("#combosBody"); if(!body) return;
    body.innerHTML = "";
    var empty = $("#combosEmpty");
    var countEl = $("#modelsTabCombosCount"); if(countEl) countEl.textContent = String(combos.length);
    if(combosState === "loading"){ if(empty){ empty.style.display = "none"; } return; }
    if(combosState === "unavailable"){ if(empty){ empty.textContent = "Combos feed unreachable — check the router and reload."; empty.style.display = "block"; } return; }
    combos.forEach(function(c){
      var tr = document.createElement("tr");
      var steps = Array.isArray(c.chain) ? c.chain.map(function(s){ return escHtml(s.provider || "—") + (s.model ? "/" + escHtml(s.model) : "") + (s.effort ? " (" + escHtml(s.effort) + ")" : ""); }).join(" → ") : "—";
      tr.innerHTML =
        '<td><span class="mono" style="font-size:12.5px; font-weight:500">' + escHtml(c.name || c.id || "—") + '</span></td>' +
        '<td style="color:var(--text-2); font-size:12.5px">' + (steps || "—") + '</td>' +
        '<td style="color:var(--text-2)">' + escHtml(c.strategy || "—") + '</td>' +
        '<td>' + (c.usable ? '<span class="status-chip ok"><span class="dot green"></span> Usable</span>' : '<span class="status-chip off">Not usable</span>') + '</td>';
      body.appendChild(tr);
    });
    if(empty){
      if(!combos.length){ empty.textContent = "No combos yet — none defined."; empty.style.display = "block"; }
      else empty.style.display = "none";
    }
  }
  function loadCombos(){
    fetch("/v1/combos").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      combosState = "live";
      combos = Array.isArray(d.combos) ? d.combos : [];
      renderCombos();
    }).catch(function(){
      combosState = "unavailable";
      renderCombos();
    });
  }
  function setModelsTab(name){
    modelsTab = name;
    var mBtn = $("#modelsTabModels"), cBtn = $("#modelsTabCombos");
    if(mBtn){ mBtn.classList.toggle("on", name === "models"); mBtn.setAttribute("aria-selected", name === "models" ? "true" : "false"); }
    if(cBtn){ cBtn.classList.toggle("on", name === "combos"); cBtn.setAttribute("aria-selected", name === "combos" ? "true" : "false"); }
    var mPanel = $("#modelsTabPanelModels"), cPanel = $("#modelsTabPanelCombos");
    if(mPanel) mPanel.style.display = name === "models" ? "" : "none";
    if(cPanel) cPanel.style.display = name === "combos" ? "" : "none";
    if(name === "combos") loadCombos();
  }
  /* ---------- Combos view (M10-5) ----------
     Full CRUD over GET/POST/PATCH/DELETE /v1/combos. The list
     read is keyed (Tier 3, guard.go): the first load tries
     without a key (works when auth is relaxed); a 401/403 shows
     the honest key state and a Load button that re-fetches
     through adminHeaders() — the same shared operator-key path
     as every mutating call, never a second auth path. Mutations
     always go through adminHeaders(). The backend rejects
     renames (PATCH with a different name is a 400), so rename is
     create-then-delete: the new name is created first, and the
     old record is removed only after the create answers 201 — a
     failed rename never loses the original. The five B3 actions
     are absent by design — no buttons, no disabled controls —
     until their backend verbs are registered in server.go. */
  var combosViewList = []; /* live rows from GET /v1/combos, this view only */
  var combosViewState = "loading"; /* loading | live | needs-key | unavailable */
  var combosViewKeyed = false; /* the last successful load sent a key */
  var combosViewEditing = null; /* id under edit, or null for create */
  var combosViewDetail = null; /* id whose detail card is open */
  /* combosViewCaps returns exactly the capabilities this combo has
     steps for. A combo record carries ONE chain — the chat routing
     chain mirrored into the routing groups (addressable as
     group:<name>/<model>) — and the backend reports no capability
     per step (the model registry carries no capability flags), so
     no other capability can honestly claim steps here. Tabs are
     built from this list only: a capability with no steps never
     renders an empty tab, and a future backend that adds
     per-capability chains only has to extend this function. */
  function combosViewCaps(c){
    void c;
    return ["chat"];
  }
  function combosViewStepLabel(s){
    var label = s.provider || "—";
    if(s.model) label += "/" + s.model;
    if(s.effort) label += "@" + s.effort;
    return label;
  }
  function combosViewById(id){
    for(var i = 0; i < combosViewList.length; i++){ if(combosViewList[i].id === id || combosViewList[i].name === id) return combosViewList[i]; }
    return null;
  }
  function combosViewRender(){
    var body = $("#combosViewBody"); if(!body) return;
    body.innerHTML = "";
    var count = $("#combosViewCount");
    var empty = $("#combosViewEmpty");
    var keyBox = $("#combosViewKey");
    var errBox = $("#combosViewError");
    if(empty) empty.style.display = "none";
    if(keyBox) keyBox.style.display = "none";
    if(errBox) errBox.style.display = "none";
    if(combosViewState === "loading"){ if(count) count.textContent = "Loading live data…"; return; }
    if(combosViewState === "needs-key"){
      if(count) count.textContent = "Needs a gateway key";
      if(keyBox) keyBox.style.display = "";
      return;
    }
    if(combosViewState === "unavailable"){
      if(count) count.textContent = "Feed unreachable";
      if(errBox){ errBox.textContent = "Combos feed unreachable — check the router and reload."; errBox.style.display = ""; }
      return;
    }
    if(count) count.textContent = combosViewList.length + (combosViewList.length === 1 ? " combo" : " combos");
    combosViewList.forEach(function(c){
      var tr = document.createElement("tr");
      var steps = Array.isArray(c.chain) ? c.chain.map(function(s){ return escHtml(combosViewStepLabel(s)); }).join(" → ") : "—";
      var viewBtn = document.createElement("button");
      viewBtn.className = "btn small"; viewBtn.textContent = "View";
      viewBtn.addEventListener("click", function(){ combosViewShowDetail(c.id || c.name); });
      var td = document.createElement("td");
      td.appendChild(viewBtn);
      tr.innerHTML =
        '<td><span class="mono" style="font-size:12.5px; font-weight:500">' + escHtml(c.name || c.id || "—") + '</span></td>' +
        '<td style="color:var(--text-2); font-size:12.5px">' + (steps || "—") + '</td>' +
        '<td style="color:var(--text-2)">' + escHtml(c.strategy || "—") + '</td>' +
        '<td>' + (c.usable ? '<span class="status-chip ok"><span class="dot green"></span> Usable</span>' : '<span class="status-chip off">Not usable</span>') + '</td>';
      tr.appendChild(td);
      body.appendChild(tr);
    });
    if(!combosViewList.length && empty){ empty.style.display = ""; }
    combosViewRenderDetail();
  }
  function combosViewRenderDetail(){
    var card = $("#combosViewDetailCard"); if(!card) return;
    var c = combosViewDetail ? combosViewById(combosViewDetail) : null;
    if(!c){ card.style.display = "none"; return; }
    card.style.display = "";
    var title = $("#combosViewDetailTitle"); if(title) title.textContent = c.name || c.id || "Combo";
    var meta = $("#combosViewDetailMeta");
    if(meta) meta.textContent = "Strategy: " + (c.strategy || "—") + " · " + (c.usable ? "Usable" : "Not usable") + (c.enabled === false ? " · Disabled" : "");
    var tabs = $("#combosViewCapTabs"); if(tabs){
      tabs.innerHTML = "";
      combosViewCaps(c).forEach(function(cap){
        var b = document.createElement("button");
        b.type = "button"; b.setAttribute("role", "tab");
        b.className = "on"; b.setAttribute("aria-selected", "true");
        b.textContent = cap.charAt(0).toUpperCase() + cap.slice(1);
        b.addEventListener("click", function(){ combosViewRenderDetail(); });
        tabs.appendChild(b);
      });
    }
    var stepsEl = $("#combosViewDetailSteps"); if(stepsEl){
      stepsEl.innerHTML = "";
      (Array.isArray(c.chain) ? c.chain : []).forEach(function(s){
        var li = document.createElement("li");
        li.innerHTML = '<span class="mono">' + escHtml(combosViewStepLabel(s)) + '</span>' +
          (s.usable ? ' <span style="color:var(--text-2)">— usable</span>' : ' <span style="color:var(--red)">— not usable' + (s.unusable_reason ? ": " + escHtml(s.unusable_reason) : "") + '</span>') +
          (s.model && s.model_verified === false ? ' <span style="color:var(--text-2)">(model not verified)</span>' : '');
        stepsEl.appendChild(li);
      });
      if(!stepsEl.children.length){
        var li0 = document.createElement("li");
        li0.textContent = "No steps — the combo has an empty chain.";
        stepsEl.appendChild(li0);
      }
    }
    var note = $("#combosViewDetailNote");
    if(note) note.textContent = "Routes as group:" + (c.name || c.id) + "/<model>. " + (c.usable ? "Every step can serve." : "At least one step cannot serve — see the flags above.");
  }
  function combosViewLoad(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return; /* adminHeaders already toasted */
    }
    combosViewState = "loading";
    combosViewRender();
    var opts = headers ? {headers: headers} : undefined;
    fetch("/v1/combos", opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("HTTP " + r.status); e.auth = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      combosViewState = "live";
      combosViewKeyed = !!useKey;
      combosViewList = Array.isArray(d.combos) ? d.combos : [];
      combosViewRender();
    }).catch(function(err){
      combosViewState = err && err.auth ? "needs-key" : "unavailable";
      combosViewRender();
    });
  }
  function combosViewShowDetail(id){
    combosViewDetail = id;
    combosViewRenderDetail();
    var card = $("#combosViewDetailCard");
    if(card) card.scrollIntoView({block: "nearest"});
  }
  function combosViewLoadStrategies(selected){
    var sel = $("#combosViewStrategySel"); if(!sel) return;
    fetch("/dashboard/strategies").then(function(r){ return r.json(); }).then(function(d){
      var list = Array.isArray(d.strategies) ? d.strategies : [];
      buildStrategyOptions(sel, list, selected || "priority", false);
      /* The three combo execution modes are valid combo strategies
         (combos_api.go) but are not global strategies, so they are
         appended here, labelled as what they are. */
      ["fusion", "pipeline", "jev"].forEach(function(mode){
        var opt = document.createElement("option");
        opt.value = mode; opt.textContent = mode + " (combo execution mode)";
        sel.appendChild(opt);
      });
      if(selected) sel.value = selected;
    }).catch(function(){ /* options stay as they are; save still validates server-side */ });
  }
  function combosViewFormError(msg){
    var el = $("#combosViewFormError"); if(!el) return;
    if(msg){ el.textContent = msg; el.style.display = ""; }
    else { el.textContent = ""; el.style.display = "none"; }
  }
  function combosViewOpenForm(mode, combo){
    combosViewEditing = (mode === "edit" && combo) ? (combo.id || combo.name) : null;
    var card = $("#combosViewFormCard"); if(!card) return;
    var title = $("#combosViewFormTitle");
    if(title) title.textContent = combosViewEditing ? "Edit combo" : "New combo";
    var nameInput = $("#combosViewNameInput");
    var chainInput = $("#combosViewChainInput");
    var hint = $("#combosViewFormHint");
    combosViewFormError(null);
    if(combo){
      if(nameInput) nameInput.value = combo.name || combo.id || "";
      if(chainInput) chainInput.value = (Array.isArray(combo.chain) ? combo.chain : []).map(function(s){ return combosViewStepLabel(s); }).join("\n");
      combosViewLoadStrategies(combo.strategy || "priority");
      if(hint) hint.textContent = "Saving with the same name updates this combo. Saving with a different name renames it: the new name is created first, then the old one is removed.";
    } else {
      if(nameInput) nameInput.value = "";
      if(chainInput) chainInput.value = "";
      combosViewLoadStrategies("priority");
      if(hint) hint.textContent = "Names must not contain \":\" or \"/\" — a combo mirrors into the routing groups. The chain is validated against the configured providers.";
    }
    card.style.display = "";
    if(mode === "rename" && nameInput){ nameInput.focus(); nameInput.select(); }
    else if(nameInput && !combo){ nameInput.focus(); }
  }
  function combosViewCloseForm(){
    var card = $("#combosViewFormCard"); if(card) card.style.display = "none";
    combosViewEditing = null;
    combosViewFormError(null);
  }
  function combosViewErrText(r, fallback){
    return r.text().then(function(t){
      var msg = fallback;
      try{ var d = JSON.parse(t); if(d && d.error) msg = d.error; }catch(e){ if(t) msg = t; }
      return msg;
    });
  }
  function combosViewSave(){
    var nameEl = $("#combosViewNameInput");
    var stratEl = $("#combosViewStrategySel");
    var chainEl = $("#combosViewChainInput");
    var name = nameEl ? nameEl.value.trim() : "";
    var strategy = stratEl ? stratEl.value : "priority";
    var chain = chainEl ? chainEl.value.split("\n").map(function(l){ return l.trim(); }).filter(function(l){ return l !== ""; }) : [];
    if(!name){ combosViewFormError("Name must not be empty."); return; }
    if(!chain.length){ combosViewFormError("Chain must not be empty — add at least one provider step."); return; }
    var saveBtn = $("#combosViewSaveBtn");
    var done = function(){ if(saveBtn) saveBtn.disabled = false; };
    if(combosViewEditing === null){
      /* adminHeaders() is read fresh per mutating fetch: it clears
         the typed key, so one shared call at the top cannot serve
         the PATCH / rename fetches below (and the sweep only sees
         a call within ~700 chars of each fetch). */
      var headers = adminHeaders(); if(!headers) return;
      if(saveBtn) saveBtn.disabled = true;
      fetch("/v1/combos", {method: "POST", headers: headers, body: JSON.stringify({name: name, chain: chain, strategy: strategy})}).then(function(r){
        if(!r.ok) return combosViewErrText(r, "Create failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
        return r.json();
      }).then(function(){
        done(); combosViewCloseForm(); toast("Combo " + name + " created — routing now");
        combosViewLoad(combosViewKeyed);
      }).catch(function(err){ done(); combosViewFormError(err.message); });
      return;
    }
    if(name === combosViewEditing){
      var headers = adminHeaders(); if(!headers) return;
      if(saveBtn) saveBtn.disabled = true;
      fetch("/v1/combos/" + encodeURIComponent(combosViewEditing), {method: "PATCH", headers: headers, body: JSON.stringify({chain: chain, strategy: strategy})}).then(function(r){
        if(!r.ok) return combosViewErrText(r, "Save failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
        return r.json();
      }).then(function(){
        done(); combosViewCloseForm(); toast("Combo " + name + " saved");
        combosViewLoad(combosViewKeyed);
      }).catch(function(err){ done(); combosViewFormError(err.message); });
      return;
    }
    /* Rename: create the new name first, delete the old one only
       after the create answers 201. */
    var oldId = combosViewEditing;
    /* One fresh read for the whole rename: the DELETE below reuses
       these headers — a second adminHeaders() call here would find
       the key already cleared and abort the delete. */
    var headers = adminHeaders(); if(!headers) return;
    if(saveBtn) saveBtn.disabled = true;
    fetch("/v1/combos", {method: "POST", headers: headers, body: JSON.stringify({name: name, chain: chain, strategy: strategy})}).then(function(r){
      if(!r.ok) return combosViewErrText(r, "Rename failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(){
      return fetch("/v1/combos/" + encodeURIComponent(oldId), {method: "DELETE", headers: headers}).then(function(r){
        if(!r.ok) throw new Error("Renamed to " + name + ", but the old combo " + oldId + " could not be removed (HTTP " + r.status + ") — remove it from the list.");
        return true;
      });
    }).then(function(){
      done(); combosViewCloseForm(); toast("Combo renamed to " + name);
      combosViewLoad(combosViewKeyed);
    }).catch(function(err){ done(); combosViewFormError(err.message); });
  }
  function combosViewDelete(){
    var c = combosViewDetail ? combosViewById(combosViewDetail) : null;
    if(!c) return;
    var id = c.id || c.name;
    if(!window.confirm("Delete combo " + id + "?\n\nThis removes the combo and its routing-group mirror at once. The providers themselves are untouched.")) return;
    var headers = adminHeaders(); if(!headers) return;
    fetch("/v1/combos/" + encodeURIComponent(id), {method: "DELETE", headers: headers}).then(function(r){
      if(!r.ok) return combosViewErrText(r, "Delete failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(){
      combosViewDetail = null; toast("Combo " + id + " deleted");
      combosViewLoad(combosViewKeyed);
    }).catch(function(err){ toast(err.message); });
  }
  var combosViewNewBtn = $("#combosViewNewBtn");
  if(combosViewNewBtn){ combosViewNewBtn.addEventListener("click", function(){ combosViewOpenForm("create", null); }); }
  var combosViewRefreshBtn = $("#combosViewRefreshBtn");
  if(combosViewRefreshBtn){ combosViewRefreshBtn.addEventListener("click", function(){ combosViewLoad(combosViewKeyed); }); }
  var combosViewLoadBtn = $("#combosViewLoadBtn");
  if(combosViewLoadBtn){ combosViewLoadBtn.addEventListener("click", function(){ combosViewLoad(true); }); }
  var combosViewSaveBtn = $("#combosViewSaveBtn");
  if(combosViewSaveBtn){ combosViewSaveBtn.addEventListener("click", combosViewSave); }
  var combosViewCancelBtn = $("#combosViewCancelBtn");
  if(combosViewCancelBtn){ combosViewCancelBtn.addEventListener("click", combosViewCloseForm); }
  var combosViewEditBtn = $("#combosViewEditBtn");
  if(combosViewEditBtn){ combosViewEditBtn.addEventListener("click", function(){ var c = combosViewDetail ? combosViewById(combosViewDetail) : null; if(c) combosViewOpenForm("edit", c); }); }
  var combosViewRenameBtn = $("#combosViewRenameBtn");
  if(combosViewRenameBtn){ combosViewRenameBtn.addEventListener("click", function(){ var c = combosViewDetail ? combosViewById(combosViewDetail) : null; if(c) combosViewOpenForm("rename", c); }); }
  var combosViewDeleteBtn = $("#combosViewDeleteBtn");
  if(combosViewDeleteBtn){ combosViewDeleteBtn.addEventListener("click", combosViewDelete); }
  function loadModels(){
    fetch("/dashboard/models" + modelFilterQuery()).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      modelsState = "live";
      models = Array.isArray(d.models) ? d.models : [];
      deprecatedHidden = d.deprecated_hidden || 0;
      contextFit = d.context_fit || null;
      modelsDev = d.models_dev || null;
      models.forEach(function(m){
        if(m.provider_id) knownProviders[m.provider_id] = m.provider_name || m.provider_id;
        if(m.category) knownCategories[m.category] = true;
      });
      renderModelFilterOptions();
      renderModels();
      renderFitSummary();
      renderModelsDevStatus();
    }).catch(function(){
      modelsState = "unavailable";
      renderModels();
      var syncEl = $("#modelSyncStatus");
      if(syncEl) syncEl.textContent = "Price/context sync status unavailable.";
    });
  }
  /* Live refresh (CHECKLIST 200): POST /dashboard/models/refresh
     re-probes every provider's model list and reports one result
     per provider — ok with its model count, failed with its reason
     (the provider keeps its last known list, and the area says
     so), or skipped with its reason. The catalog then reloads. */
  var modelRefreshBtnHtml = null;
  function refreshModels(){
    var btn = $("#modelRefreshBtn");
    var el = $("#modelRefreshStatus");
    if(btn){
      if(modelRefreshBtnHtml === null) modelRefreshBtnHtml = btn.innerHTML;
      btn.disabled = true;
      btn.innerHTML = "Refreshing…";
    }
    if(el){ el.style.display = "block"; el.textContent = "Re-probing every provider's model list…"; }
    var refreshHeaders = adminHeaders();
    if(!refreshHeaders){
      if(btn){ btn.disabled = false; btn.innerHTML = modelRefreshBtnHtml; }
      if(el){ el.textContent = "Model refresh needs an admin gateway key — type it in the sidebar Operator key field and try again."; }
      return;
    }
    fetch("/dashboard/models/refresh", {method: "POST", headers: refreshHeaders}).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(btn){ btn.disabled = false; btn.innerHTML = modelRefreshBtnHtml; }
      if(!el) return;
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        el.innerHTML = '<span class="bad">Refresh failed: ' + escHtml(msg) + '</span>';
        return;
      }
      var d = res.body || {};
      var providers = Array.isArray(d.providers) ? d.providers : [];
      var html = '<div><strong>Refreshed ' + (d.refreshed_at ? fmtSyncTime(d.refreshed_at) : "just now") + '</strong> — ' + (d.ok || 0) + ' ok · ' + (d.failed || 0) + ' failed · ' + (d.skipped || 0) + ' skipped · ' + (d.total || 0) + ' provider' + ((d.total || 0) === 1 ? "" : "s") + '.</div>';
      providers.forEach(function(p){
        var n = p.models ? p.models.length : 0;
        var line = '<div class="line"><span class="prov">' + escHtml(p.provider_name || p.provider_id || "—") + '</span>';
        if(p.status === "ok"){
          line += '<span class="ok">ok</span><span>' + n + ' model' + (n === 1 ? "" : "s") + '</span>';
        } else if(p.status === "failed"){
          line += '<span class="bad">failed</span><span class="reason">' + escHtml(p.error || "unknown error") + ' — kept its last known list</span>';
        } else {
          line += '<span>skipped</span><span class="reason">' + escHtml(p.error || "provider disabled") + '</span>';
        }
        line += '</div>';
        html += line;
      });
      el.innerHTML = html;
      loadModels();
    }).catch(function(err){
      if(btn){ btn.disabled = false; btn.innerHTML = modelRefreshBtnHtml; }
      if(el) el.innerHTML = '<span class="bad">Refresh failed: ' + escHtml(err.message) + '</span>';
    });
  }
  loadModels();
  loadModelsHealth();
  loadCombos();
  loadGroups();
  $("#modelSearch").addEventListener("input", function(e){ modelQuery = e.target.value.trim().toLowerCase(); renderModels(); });
  $("#modelDeprecatedToggle").addEventListener("change", function(e){ includeDeprecated = e.target.checked; loadModels(); });
  $("#modelProviderFilter").addEventListener("change", function(e){ modelProviderFilter = e.target.value; loadModels(); });
  $("#modelCategoryFilter").addEventListener("change", function(e){ modelCategoryFilter = e.target.value; loadModels(); });
  $("#modelMaxPrice").addEventListener("change", function(e){ modelMaxPrice = e.target.value.trim(); loadModels(); });
  $("#modelMinContext").addEventListener("change", function(e){ modelMinContext = e.target.value.trim(); loadModels(); });
  $("#modelShortlistOnly").addEventListener("change", function(e){ modelShortlistOnly = e.target.checked; loadModels(); });
  $("#modelRefreshBtn").addEventListener("click", refreshModels);
  $("#modelsTabModels").addEventListener("click", function(){ setModelsTab("models"); });
  $("#modelsTabCombos").addEventListener("click", function(){ setModelsTab("combos"); });
  $("#modelBody").addEventListener("click", function(e){
    var btn = e.target && e.target.closest ? e.target.closest("[data-test-model]") : null;
    if(!btn) return;
    testModelHealth(btn.getAttribute("data-test-provider") || "", btn.getAttribute("data-test-model") || "", btn);
  });

  /* ---------- Routing groups: live member health (CHECKLIST 174) ---------- */
  /* Every group comes from GET /dashboard/groups — the operator-defined
     groups under routing.groups in the config file, with live member
     health from the engine (enabled flag, breaker state, real attempt
     counts). A member with no attempts yet shows "No attempts yet" —
     never a 0% success rate or a 0 ms latency it never measured. The
     member order is the config order — the try order. */
  var groups = []; /* live rows from the feed */
  var groupsState = "loading"; /* loading | live | unavailable */
  function memberHealthLabel(m){
    if(!m.enabled) return '<span class="status-chip off">Disabled</span>';
    if(m.breaker_open) return '<span class="status-chip off" title="Circuit breaker is open — this provider is skipped until its cooldown ends.">Breaker open</span>';
    if(!m.has_signal) return '<span class="status-chip" title="No request has reached this provider yet, so there is nothing measured to show.">No attempts yet</span>';
    return '<span class="status-chip ok"><span class="dot green"></span> ' + Math.round(m.success_rate * 100) + '% · ' + fmtNum(m.attempts) + ' attempts</span>';
  }
  function renderGroups(){
    var body = $("#groupsBody");
    if(!body) return;
    if(groupsState === "loading"){ body.textContent = "Loading routing groups…"; return; }
    if(groupsState === "unavailable"){ body.textContent = "Routing-groups feed unreachable — check the router and reload."; return; }
    if(!groups.length){
      body.textContent = "No routing groups configured — define them under routing.groups.";
      return;
    }
    var html = "";
    groups.forEach(function(g){
      html += '<div style="margin-bottom:12px"><div style="font-weight:600; margin-bottom:6px"><span class="mono">' + escHtml(g.name) + '</span> <span style="color:var(--text-3); font-weight:400">· ' + g.members.length + ' member' + (g.members.length === 1 ? "" : "s") + ' in try order</span></div>';
      (g.members || []).forEach(function(m, i){
        var latency = m.has_signal ? fmtHistMs(m.latency_ms) : "—";
        var effort = m.effort ? '<span class="status-chip" title="Reasoning effort this entry runs at — the same model at a different effort is a distinct route.">effort: ' + escHtml(m.effort) + '</span>' : '';
        html += '<div style="display:flex; align-items:center; gap:10px; padding:6px 0; border-top:1px solid var(--border)"><span class="mono" style="color:var(--text-3); width:18px">' + (i + 1) + '.</span><span class="mono" style="font-size:12.5px">' + escHtml(m.name || m.provider_id) + '</span>' + effort + '<span style="flex:1"></span><span style="color:var(--text-2); font-size:12.5px">avg ' + latency + '</span>' + memberHealthLabel(m) + '</div>';
      });
      html += '</div>';
    });
    body.innerHTML = html;
  }
  function loadGroups(){
    fetch("/dashboard/groups").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      groupsState = "live";
      groups = Array.isArray(d.groups) ? d.groups : [];
      renderGroups();
    }).catch(function(){
      groupsState = "unavailable";
      renderGroups();
    });
  }

  /* ---------- Local capabilities: live readiness (503 + Retry-After) ---------- */
  /* Every row comes from GET /dashboard/readiness — the gateway's own
     local capabilities (e.g. the local Ollama runtime) with their live
     ready state. A capability that is not ready answers 503 with the
     Retry-After shown here, instead of failing silently. An empty list
     means no local capability is registered — nothing here is
     gateway-provided, so nothing can be unready. */
  function loadReadiness(){
    var body = $("#readinessBody");
    fetch("/dashboard/readiness").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var caps = Array.isArray(d.capabilities) ? d.capabilities : [];
      if(!caps.length){
        if(body) body.textContent = "No local capabilities registered.";
        return;
      }
      var html = "";
      caps.forEach(function(c){
        var chip = c.ready
          ? '<span class="status-chip ok"><span class="dot green"></span> Ready</span>'
          : '<span class="status-chip off">Not ready — 503, retry in ' + (c.retry_after_seconds || 30) + 's</span>';
        html += '<div style="display:flex; justify-content:space-between; align-items:center; gap:12px; padding:6px 0"><span class="mono" style="font-size:13px">' + escHtml(c.name || "—") + '</span>' + chip + '</div>';
      });
      if(body) body.innerHTML = html;
    }).catch(function(){
      if(body) body.textContent = "Capability state unavailable — check the router and reload.";
    });
  }
  loadReadiness();

  /* ---------- Requests / logs: live ledger rows only ---------- */
  /* Every row comes from GET /dashboard/logs — real attempts recorded
     in the ledger (provider, model, tokens, cost, latency, outcome).
     Each row is one attempt: a request that failed over appears as
     its failed attempt plus its successful retry. A row marked
     "shared" was served from a coalesced flight and always carries
     zero tokens and zero cost. Before any traffic the tables keep
     their honest empty states. */
  var recentEvents = []; /* newest first, for Overview */
  /* liveFeedState tracks whether the Live routing feed is actually
     flowing, so its "Streaming" chip never claims a live feed the
     router did not answer: "loading" | "live" | "unavailable". */
  var liveFeedState = "loading";
  var logEvents = []; /* newest first, current Logs filter */
  var logFilter = "all";
  /* traceAttempts / traceState: the latest route trace (GET
     /dashboard/trace) — the most recent request's attempts, in
     order, with the fallback reason on each failed attempt.
     "loading" | "live" | "unavailable", like liveFeedState. */
  var traceAttempts = [];
  var traceState = "loading";
  /* traceFit is the fit-check decision of the most recent request
     (GET /dashboard/trace carries it as context_fit) — null
     before any request reached the fit gate. renderTraceInto
     renders its one-line summary above the attempts. */
  var traceFit = null;
  /* traceContract is the per-request routing contract of the most
     recent request (GET /dashboard/trace carries it as contract)
     — null when the request carried no contract. renderTraceInto
     renders its summary + every exclusion above the attempts. */
  var traceContract = null;
  /* traceEndpoint is the API surface the most recent request was
     made to (GET /dashboard/trace carries it as endpoint —
     CHECKLIST 171-172): "" for chat completions, "embeddings" or
     "rerank" for those calls. renderTraceInto renders a line for
     a non-chat surface above the attempts; chat renders no line
     (it is the default surface). */
  var traceEndpoint = "";
  /* traceTreePath is the strategy-tree path of the most recent
     request (GET /dashboard/trace carries it as
     strategy_tree_path — CHECKLIST 177): the strategy of every
     internal node on the way down, ending with the serving
     provider ID. renderTraceInto renders it as one line above
     the attempts; null when no tree ordered the request. */
  var traceTreePath = null;
  /* traceHedge is the hedge decision of the most recent request
     (GET /dashboard/trace carries it as hedge, with the delay
     as hedge_delay_ms — CHECKLIST 191): "armed" (the default
     hedge raced the first attempt against the second after the
     delay), "disabled-explicit-order" (no hedge: the chain
     order was explicit — contract order, group order, or
     strategy-tree order), or "disabled-exempt" (no hedge: the
     request is replay-exempt). renderTraceInto renders it as
     one line above the attempts; "" when no hedge decision was
     recorded for the request. */
  var traceHedge = "";
  var traceHedgeDelayMs = 0;
  /* traceCompression is the lossless-first compression applied to
     the most recent request (GET /dashboard/trace carries it as
     compression — CHECKLIST 183-184): before/after prompt tokens,
     tokens saved, whether lossy trimming ran, and the source
     (per request / model config). renderTraceInto renders its one
     line above the attempts; null when the request was not
     compressed — an absent line is more honest than a zeroed one. */
  var traceCompression = null;
  function fitSummaryLine(){
    if(!traceFit) return "";
    if(!traceFit.checked) return "Fit check skipped — the local token count failed, so the full chain was tried.";
    var chain = traceFit.chain_used === "context_fallback" ? "served via the dedicated long-context fallback chain"
      : traceFit.chain_used === "none" ? "no configured model fits — refused before any provider was called"
      : "served via the requested chain";
    return "Fit check: prompt ~" + fmtNum(traceFit.prompt_tokens) + " tokens (local estimate) + " + fmtNum(traceFit.reserve_tokens) + " reserved → needs ~" + fmtNum(traceFit.required_tokens) + " · " + chain + ".";
  }
  /* Compression line (CHECKLIST 183-184): before → after prompt
     tokens and the saving, with the mode (lossless, or lossless +
     lossy when the per-call lossy opt-in ran) and where the
     decision came from. Token counts are local estimates, never
     provider-reported. */
  function compressionSummaryLine(){
    if(!traceCompression || !traceCompression.applied) return "";
    var mode = traceCompression.lossy_applied ? "lossless + lossy" : "lossless";
    var src = traceCompression.source === "model-config" ? "model config" : traceCompression.source === "request" ? "per request" : "";
    var s = "Compression (" + mode + (src ? ", " + src : "") + "): " + fmtNum(traceCompression.before_tokens) + " → " + fmtNum(traceCompression.after_tokens) + " prompt tokens · saved " + fmtNum(traceCompression.saved_tokens);
    if(traceCompression.lossy_applied && Number(traceCompression.lossy_max_tokens || 0) > 0) s += " · capped at " + fmtNum(traceCompression.lossy_max_tokens);
    if(traceCompression.verified) s += " · equivalence verified";
    return s;
  }
  /* Hedge line (CHECKLIST 191): what the engine decided about
     hedging for the most recent request. "armed" names the real
     configured delay from the feed (never a hard-coded 150);
     "disabled-explicit-order" says the chain order was explicit
     and the first pick was never raced; "disabled-exempt" says
     the request had exactly one attempt by design. "" renders
     nothing — no hedge decision was recorded for the request. */
  function hedgeSummaryLine(){
    if(traceHedge === "armed"){
      var d = Number(traceHedgeDelayMs || 0);
      return "Hedging armed — the first attempt is raced against the second after " + (d > 0 ? fmtNum(d) + " ms" : "the hedge delay") + ".";
    }
    if(traceHedge === "disabled-explicit-order"){
      return "Hedging off — explicit chain order (contract, group, or strategy tree): the first pick is never raced by a hedge.";
    }
    if(traceHedge === "disabled-exempt"){
      return "Hedging off — replay-exempt request, exactly one attempt.";
    }
    return "";
  }
  /* ---------- Per-request routing contract (CHECKLIST 158) ----------
     The contract the last request carried (GET /dashboard/trace
     "contract"): the controls as applied, the effective strategy,
     and every provider excluded with its reason. Real data only:
     null before any contracted request, so the block renders
     nothing until a client actually sends a "routing" object. */
  function exclusionReasonLabel(reason){
    switch(reason){
      case "not_in_only": return "not in routing.only";
      case "excluded": return "in routing.exclude";
      case "not_in_order": return "not listed in routing.order";
      case "over_max_price": return "price above routing.max_price";
      case "price_unknown": return "price unknown — ceiling cannot be verified";
      case "data_collection_deny": return "training-data policy not verified for data_collection=deny";
      default: return reason ? escHtml(reason) : "excluded by the routing contract";
    }
  }
  function contractSummaryLine(){
    if(!traceContract) return "";
    var c = traceContract;
    var parts = [];
    if(Array.isArray(c.order) && c.order.length) parts.push("order=[" + c.order.join(", ") + "]");
    if(Array.isArray(c.only) && c.only.length) parts.push("only=[" + c.only.join(", ") + "]");
    if(Array.isArray(c.exclude) && c.exclude.length) parts.push("exclude=[" + c.exclude.join(", ") + "]");
    if(c.sort) parts.push("sort=" + c.sort);
    if(c.max_price){
      var legs = [];
      if(c.max_price.input != null) legs.push("input ≤ $" + c.max_price.input + "/1M");
      if(c.max_price.output != null) legs.push("output ≤ $" + c.max_price.output + "/1M");
      if(legs.length) parts.push("max_price " + legs.join(", "));
    }
    if(c.data_collection) parts.push("data_collection=" + c.data_collection);
    if(c.group) parts.push("group=" + c.group);
    if(c.strategy) parts.push("strategy: " + c.strategy);
    if(!parts.length) return "";
    return "Routing contract: " + parts.join(" · ") + ".";
  }
  function fmtClock(iso){
    var d = new Date(iso);
    if(isNaN(d.getTime())) return "—";
    return d.toLocaleTimeString("en-GB", { hour:"2-digit", minute:"2-digit", second:"2-digit" });
  }
  function fmtMoney4(v){ return "$" + Number(v || 0).toFixed(4); }
  function logStatusChip(ev){
    if(ev.ok){
      return '<span class="status-chip ok"><span class="dot green"></span> 200 OK</span>' +
        (ev.shared ? ' <span class="tag">shared</span>' : '');
    }
    return '<span class="status-chip" style="color:var(--red); background:var(--red-bg)"><span class="dot red"></span> Error</span>';
  }
  function endpointLabel(ev){
    /* The API surface the attempt was made to (CHECKLIST
       171-172): "" (chat completions — including every row
       recorded before the field existed) renders as "chat";
       "embeddings" / "rerank" render as themselves. An unknown
       value renders verbatim — it is data from the ledger, not
       a guess. */
    var ep = ev.endpoint || "";
    if(!ep || ep === "chat_completions") return "chat";
    return escHtml(ep);
  }
  function logRowHTML(ev, withSplit){
    /* Token-type split: prompt / completion, plus the reasoning
       subset of completion (provider-reported only — "—" when the
       upstream reported no reasoning split) and the local-estimate
       marker: a row whose prompt count is a local tiktoken
       estimate (upstream reported no usage) shows "~" before the
       tokens and "est." — never presented as reported. */
    var toks = withSplit
      ? fmtNum(ev.prompt_tokens) + " / " + fmtNum(ev.completion_tokens)
      : fmtNum(ev.total_tokens);
    if(ev.local_estimate) toks = "~" + toks + " est.";
    var reasoning = "—";
    var nReason = Number(ev.reasoning_tokens || 0);
    if(nReason > 0) reasoning = fmtNum(nReason);
    /* Cached tokens + share: provider-reported only. A request
       whose upstream reported no cached tokens shows "—", never
       a guessed 0% — 0 cached of a known prompt split is 0%. */
    var cached = "—";
    var nCached = Number(ev.cached_tokens || 0);
    if(nCached > 0){
      cached = fmtNum(nCached);
      var nPrompt = Number(ev.prompt_tokens || 0);
      if(nPrompt > 0) cached += " (" + Math.round(nCached / nPrompt * 1000) / 10 + "%)";
    }
    /* Compression saving (CHECKLIST 183-184): local-estimate
       tokens saved on this request's prompt, or "—" when the
       request was not compressed — never a guessed 0. */
    var saved = "—";
    var nSaved = Number(ev.compression_saved_tokens || 0);
    if(nSaved > 0) saved = fmtNum(nSaved);
    return '<td class="mono" style="font-size:12px; color:var(--text-2)">' + fmtClock(ev.ts) + '</td>' +
      '<td><span class="mono" style="font-size:12.5px">' + escHtml(ev.model || "—") + '</span></td>' +
      '<td style="color:var(--text-2)">' + endpointLabel(ev) + '</td>' +
      '<td style="color:var(--text-2)">' + escHtml(ev.provider || "—") + '</td>' +
      '<td class="num">' + toks + '</td>' +
      '<td class="num">' + reasoning + '</td>' +
      '<td class="num">' + cached + '</td>' +
      '<td class="num">' + saved + '</td>' +
      '<td class="num">' + fmtNum(ev.latency_ms) + ' ms</td>' +
      '<td class="num">' + fmtMoney4(ev.cost_usd) + '</td>' +
      '<td>' + logStatusChip(ev) + '</td>';
  }
  function renderRecent(){
    var body = $("#recentBody"); body.innerHTML = "";
    recentEvents.slice(0, 6).forEach(function(ev){
      var tr = document.createElement("tr");
      tr.innerHTML = logRowHTML(ev, false);
      body.appendChild(tr);
    });
    var empty = $("#recentEmpty");
    if(empty) empty.style.display = recentEvents.length ? "none" : "block";
  }
  function loadRecent(){
    fetch("/dashboard/logs?limit=6&filter=all").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      liveFeedState = "live";
      recentEvents = Array.isArray(d.events) ? d.events : [];
      renderRecent();
      renderLiveFeed();
    }).catch(function(){ liveFeedState = "unavailable"; renderLiveFeed(); /* keep the honest empty state */ });
    loadTrace(); /* same refresh cycle as the Live routing feed */
    loadReasoning(); /* same refresh cycle as the Live routing feed */
    loadRegionFailover(); /* same refresh cycle as the Live routing feed */
    loadStreamLifetime(); /* same refresh cycle as the Live routing feed */
    loadResponses(); /* same refresh cycle as the Live routing feed */
  }
  function loadLogs(){
    fetch("/dashboard/logs?limit=100&filter=" + encodeURIComponent(logFilter)).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      logEvents = Array.isArray(d.events) ? d.events : [];
      renderLogs();
      /* M10-8: Proxy and Timeline render from this same logEvents
         array — they are filtered views of one feed, never a refetch. */
      if(logView === "proxy") renderProxyLogs();
      else if(logView === "timeline") renderTimelineLogs();
    }).catch(function(){ /* keep the honest empty state */ });
    loadTrace(); /* same refresh cycle as the Logs feed */
    loadResponses(); /* same refresh cycle as the Logs feed */
  }
  function renderLogs(){
    var body = $("#logBody"); body.innerHTML = "";
    logEvents.forEach(function(ev){
      var tr = document.createElement("tr");
      tr.innerHTML = logRowHTML(ev, true);
      body.appendChild(tr);
    });
    var empty = $("#logEmpty");
    if(empty) empty.style.display = logEvents.length ? "none" : "block";
  }
  /* M10-8 log views: Proxy / Console / Timeline are filtered views of
     the SAME request-log feed — never separate data sources. Proxy and
     Timeline render from the same logEvents array the All table
     renders; Console reads GET /api/logs, the server-side event
     lines of that same log (redacted, newest first). */
  var logView = "all";
  function renderProxyLogs(){
    var body = $("#logProxyBody"); if(!body) return;
    body.innerHTML = "";
    logEvents.forEach(function(ev){
      var tr = document.createElement("tr");
      tr.innerHTML = '<td class="mono" style="font-size:12px; color:var(--text-2)">' + fmtClock(ev.ts) + '</td>' +
        '<td style="color:var(--text-2)">' + escHtml(ev.provider || "—") + '</td>' +
        '<td><span class="mono" style="font-size:12.5px">' + escHtml(ev.model || "—") + '</span></td>' +
        '<td style="color:var(--text-2)">' + endpointLabel(ev) + '</td>' +
        '<td class="num">' + fmtNum(ev.latency_ms) + ' ms</td>' +
        '<td>' + logStatusChip(ev) + '</td>';
      body.appendChild(tr);
    });
    var empty = $("#logProxyEmpty");
    if(empty) empty.style.display = logEvents.length ? "none" : "block";
  }
  function renderTimelineLogs(){
    var list = $("#logTimelineList"); if(!list) return;
    list.innerHTML = "";
    /* Chronological: the feed is newest-first, so walk it backwards. */
    for(var i = logEvents.length - 1; i >= 0; i--){
      var ev = logEvents[i];
      var row = document.createElement("div");
      row.style.cssText = "display:flex; gap:10px; align-items:baseline; padding:6px 0; border-top:1px solid var(--line)";
      row.innerHTML = '<span class="mono" style="font-size:12px; color:var(--text-2); white-space:nowrap">' + fmtClock(ev.ts) + '</span>' +
        '<span style="color:var(--text-2)">' + escHtml(ev.provider || "—") + ' / ' + escHtml(ev.model || "—") + '</span>' +
        '<span style="margin-left:auto">' + logStatusChip(ev) + '</span>';
      list.appendChild(row);
    }
    var empty = $("#logTimelineEmpty");
    if(empty) empty.style.display = logEvents.length ? "none" : "block";
  }
  function loadConsoleLogs(){
    var msg = $("#consoleLoadMsg"); if(msg) msg.textContent = "";
    var keyEl = $("#consoleKey");
    var headers = {};
    var key = keyEl ? keyEl.value.trim() : "";
    /* GET /api/logs needs the admin scope: the key is typed fresh
       here, sent once as Authorization: Bearer, never stored. */
    if(key) headers["Authorization"] = "Bearer " + key;
    fetch("/api/logs?limit=100", {headers: headers}).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var lines = Array.isArray(d.lines) ? d.lines : [];
      var box = $("#logConsoleLines"); if(!box) return;
      if(!d.captured){
        box.textContent = "";
        var e0 = $("#logConsoleEmpty");
        /* captured:false means this server instance has no log
           capture ring attached — it does NOT mean the feature is
           missing: the shipped binary wires a real capture ring
           (WithAPILogCapture in the main entrypoint) and serves its
           own redacted log lines here. State the honest empty
           condition; never claim the build lacks the feature. */
        if(e0){ e0.style.display = "block"; e0.textContent = "No server log lines captured yet — this instance has no log capture attached. Lines appear here once capture is on and the server logs."; }
        return;
      }
      box.textContent = lines.map(function(l){ return (l.at ? fmtClock(l.at) + "  " : "") + (l.line || ""); }).join("\n");
      var e1 = $("#logConsoleEmpty"); if(e1) e1.style.display = lines.length ? "none" : "block";
    }).catch(function(err){
      var box = $("#logConsoleLines"); if(box) box.textContent = "";
      var e2 = $("#logConsoleEmpty");
      if(e2){ e2.style.display = "block"; e2.textContent = "Console lines unavailable — GET /api/logs needs an admin-scoped gateway key (" + (err && err.message ? err.message : "fetch failed") + "). Type the key above and press Load console lines."; }
    });
  }
  function setLogView(v){
    logView = v;
    $$("#logViewSeg button").forEach(function(x){ x.classList.toggle("on", x.getAttribute("data-logview") === v); });
    var show = function(id, on){ var el = $(id); if(el) el.style.display = on ? "" : "none"; };
    show("#logViewAll", v === "all");
    show("#logViewProxy", v === "proxy");
    show("#logViewConsole", v === "console");
    show("#logViewTimeline", v === "timeline");
    if(v === "proxy") renderProxyLogs();
    if(v === "console") loadConsoleLogs();
    if(v === "timeline"){ renderTimelineLogs(); loadTrace(); }
  }
  loadRecent();
  loadLogs();
  $$("#logSeg button").forEach(function(b){
    b.addEventListener("click", function(){
      $$("#logSeg button").forEach(function(x){ x.classList.remove("on"); });
      b.classList.add("on"); logFilter = b.getAttribute("data-log"); loadLogs();
    });
  });
  $$("#logViewSeg button").forEach(function(b){
    b.addEventListener("click", function(){ setLogView(b.getAttribute("data-logview")); });
  });
  $("#consoleLoadBtn").addEventListener("click", function(){ loadConsoleLogs(); });
  $("#exportLogsBtn").addEventListener("click", function(){
    if(!logEvents.length){ toast("Nothing to export — no requests yet"); return; }
    function csvCell(v){ v = String(v == null ? "" : v); return /[",\n]/.test(v) ? '"' + v.replace(/"/g, '""') + '"' : v; }
    var csv = "time,model,endpoint,provider,tokens_in,tokens_out,reasoning_tokens,cached_tokens,cache_write_tokens,local_estimate,latency_ms,cost_usd,ok,shared\n" +
      logEvents.map(function(ev){ return [ev.ts, ev.model, ev.endpoint || "", ev.provider, ev.prompt_tokens, ev.completion_tokens, ev.reasoning_tokens || 0, ev.cached_tokens || 0, ev.cache_write_tokens || 0, ev.local_estimate ? "1" : "0", ev.latency_ms, Number(ev.cost_usd || 0).toFixed(4), ev.ok ? "1" : "0", ev.shared ? "1" : "0"].map(csvCell).join(","); }).join("\n");
    var a = document.createElement("a");
    a.href = "data:text/csv;charset=utf-8," + encodeURIComponent(csv);
    a.download = "codvian-router-logs.csv"; document.body.appendChild(a); a.click(); a.remove();
    toast("Logs exported as CSV");
  });

  /* Live feed (Overview): the newest real requests, nothing else.
     No invented rows, no random latencies — the feed shows the same
     ledger rows as Recent requests, refreshed with them. */
  function renderLiveFeed(){
    var feed = $("#liveFeed"); if(!feed) return;
    /* The "Streaming" chip reflects the feed's real state: it only
       claims a live feed after /dashboard/logs answered. */
    var chip = $("#liveFeedChip");
    if(chip){
      if(liveFeedState === "live"){ chip.className = "status-chip ok"; chip.innerHTML = '<span class="dot green"></span> Streaming'; }
      else if(liveFeedState === "unavailable"){ chip.className = "status-chip off"; chip.innerHTML = '<span class="dot grey"></span> Feed unavailable'; }
      else { chip.className = "status-chip off"; chip.innerHTML = '<span class="dot grey"></span> Loading…'; }
    }
    feed.innerHTML = "";
    if(!recentEvents.length){
      var empty = document.createElement("div");
      empty.className = "feed-empty";
      empty.textContent = "No requests yet — send your first request.";
      feed.appendChild(empty);
      return;
    }
    recentEvents.slice(0, 5).forEach(function(ev){
      var row = document.createElement("div"); row.className = "feed-row";
      /* Non-chat calls name their surface (CHECKLIST 171-172):
         "embeddings · via prov-a" / "rerank · via prov-a" — a
         chat call keeps the plain "via prov-a". */
      var epRaw = ev.endpoint || "";
      var via = (epRaw && epRaw !== "chat_completions")
        ? escHtml(epRaw) + " · via " + escHtml(ev.provider || "—")
        : "via " + escHtml(ev.provider || "—");
      row.innerHTML = '<span class="time mono">' + fmtClock(ev.ts) + '</span>' +
        '<span class="dot ' + (ev.ok ? "green" : "red") + '"></span>' +
        '<span class="model mono" style="font-size:12.5px">' + escHtml(ev.model || "—") + '</span>' +
        '<span class="to">' + via + '</span>' +
        '<span class="lat mono">' + fmtNum(ev.latency_ms) + ' ms</span>';
      feed.appendChild(row);
    });
  }
  renderLiveFeed();

  /* ---------- Latest route trace (GET /dashboard/trace) ----------
     The route trace of the most recently finished request, attempt
     by attempt, with the error-taxonomy fallback reason on each
     failed attempt ("model_not_found", "rate_limited",
     "request_invalid", ...) — and the context-window fit-check
     decision (context_fit) rendered as a summary above the
     attempts, with "skipped_context_fit" rows for models too
     small for the prompt. Real data only: before any request the
     feed answers an empty list and both views keep their honest
     empty states; a failed fetch says the feed is unavailable. */
  function traceReasonLabel(reason, outcome){
    if(outcome === "success") return "served the request";
    if(outcome === "skipped_context_fit") return "context too small for this prompt — skipped before dialling";
    /* Hedge race outcomes (CHECKLIST 191): the loser was cancelled
       when another target won the race; it is not an upstream
       failure. The winner carries outcome success, tagged per-row
       by hedgeRoleLabel below. */
    if(outcome === "hedged_cancelled") return "hedge loser — cancelled once another target won the race";
    /* Skipped candidates: never dialled, with the exact gate that
       skipped them, so an empty-looking row still explains itself. */
    if(outcome === "skipped_breaker") return "circuit breaker open for this provider — skipped before dialling";
    if(outcome === "skipped_cooldown") return "provider in cooldown after an earlier failure — skipped";
    if(outcome === "skipped_zero_quota") return "zero quota remaining on this provider — skipped";
    if(outcome === "skipped_max_attempts") return "beyond the attempt budget — never dialled";
    /* Replay-exempt skips (CHECKLIST 171-172): the target was
       never dialled — it lacks the endpoint, or had no live
       client — so there is nothing to fall back from. */
    if(outcome === "skipped_unsupported") return "endpoint not offered by this target — skipped";
    if(outcome === "skipped_no_client") return "no live client — skipped";
    switch(reason){
      case "model_not_found": return "model not found — fell back";
      case "not_found": return "target returned 404 — fell back";
      case "rate_limited": return "rate limited — fell back";
      case "quota_exhausted": return "quota exhausted — fell back";
      case "overloaded": return "overloaded — fell back";
      case "upstream_error": return "upstream error — fell back";
      case "invalid_response": return "invalid upstream response — fell back";
      case "empty_stream": return "empty stream — failed over before commit";
      case "transport_error": return "connection failed — fell back";
      case "panic_recovered": return "panic in provider — recovered, fell back";
      case "timeout": return "timed out — fell back";
      case "endpoint_unsupported": return "endpoint not offered — fell back";
      case "request_invalid": return "invalid request — stopped, no fallback";
      case "auth_failed": return "bad key — stopped, no fallback";
      case "forbidden": return "forbidden — stopped, no fallback";
      case "content_refused": return "content refused — refusal chain, not a failure";
      case "async_guardrail_blocked": return "stream cut by async guardrail — policy refusal (-32001)";
      case "unrepresentable": return "request not representable — stopped, no fallback";
      case "cancelled": return "cancelled";
      case "concurrency_limited": return "shed by concurrency limit — skipped";
      default: return reason ? escHtml(reason) : escHtml(outcome || "—");
    }
  }
  function traceDotClass(outcome){
    if(outcome === "success") return "green";
    if(outcome === "content_refused") return "amber";
    if(outcome === "async_guardrail_blocked") return "amber";
    if(outcome === "error" || outcome === "rate_limited" || outcome === "stream_error" || outcome === "empty_stream") return "red";
    return "grey";
  }
  function fmtBytes(n){
    n = Number(n || 0);
    if(n < 1024) return n + " B";
    return (n / 1024).toFixed(1).replace(/\.0$/, "") + " KiB";
  }
  /* Preread label for one trace attempt (CHECKLIST 134): what the
     streaming preread buffer did before commit — held events,
     empty stream, or exempt (never replayed). "" (non-streaming
     attempts, or a stream that errored before commit) renders
     nothing: no label is more honest than an invented one. */
  function prereadLabel(at){
    var pr = at.preread || "";
    if(!pr) return "";
    if(pr === "held"){
      var n = Number(at.preread_events || 0);
      if(n <= 0) return "preread: committed on first content (0 events held)";
      return "preread: held " + n + " event" + (n === 1 ? "" : "s") + " (" + fmtBytes(at.preread_bytes) + ") before commit";
    }
    if(pr === "empty") return "preread: empty stream — failed over before commit";
    if(pr.indexOf("exempt:") === 0) return "preread: exempt (" + pr.slice(7) + ") — never replayed";
    return "preread: " + pr;
  }
  /* Retry-After label for one trace attempt (CHECKLIST 167-168):
     the hint the upstream sent and what the router did with it —
     abandoned (≥60s: the target was not retried in this request),
     floored (<10s: the retry path waited 10s), capped (cut down to
     the router's Retry-After cap), or honoured (waited as given).
     No hint renders nothing: an absent hint is not a 0s hint. */
  function fmtRetrySecs(v){
    v = Number(v || 0);
    if(v % 1 === 0) return String(v);
    return v.toFixed(1).replace(/\.0$/, "");
  }
  function retryAfterLabel(at){
    var ra = at.retry_after;
    if(!ra || !(Number(ra.seconds) >= 0) || !ra.decision) return "";
    var secs = fmtRetrySecs(ra.seconds);
    if(ra.decision === "abandoned") return "Retry-After " + secs + "s — target abandoned (≥60s), moved on";
    if(ra.decision === "floored") return "Retry-After " + secs + "s — floored to 10s";
    if(ra.decision === "capped") return "Retry-After " + secs + "s — wait capped at " + fmtRetrySecs(ra.wait_seconds) + "s";
    return "Retry-After " + secs + "s — waited " + fmtRetrySecs(ra.wait_seconds) + "s";
  }
  /* Terminal label for one trace attempt (CHECKLIST 153-154):
     how this attempt's stream ended, from the real trace data —
     "done" (terminal Done event, rendered as [DONE]), "error"
     (terminal error event after content was committed, rendered
     as an SSE error frame followed by [DONE]), "cancelled" (the
     client went away before the stream finished). "" renders
     nothing: a pre-commit failover and a non-streaming attempt
     never reach a terminal state for the client, and an absent
     label is more honest than an invented one. */
  function terminalLabel(at){
    switch(at.terminal){
      case "done": return "ended [DONE]";
      case "error": return "ended: error + [DONE]";
      case "cancelled": return "cancelled — stream ended";
      default: return "";
    }
  }
  /* Region step label for one trace attempt (CHECKLIST 257-258):
     the region-aware failover step this attempt represents —
     cross-region (same model, another declared region),
     equivalent-model, or self-hosted. "" renders nothing: the
     first attempt, a same-target retry and a same-model
     same-region hop are not region steps. The region itself
     renders separately (regionLabel): "" when undeclared — an
     unknown region is never shown as a default. */
  function regionStepLabel(at){
    switch(at.failover_step){
      case "cross-region": return "cross-region failover — same model, another region";
      case "equivalent-model": return "equivalent-model failover";
      case "self-hosted": return "self-hosted failover";
      default: return "";
    }
  }
  function regionLabel(at){
    var r = at.region || "";
    if(!r) return "";
    return "region: " + r;
  }
  /* Reasoning handoff label for one trace attempt (CHECKLIST
     163-164): how the reasoning state crossed this hop — preserved
     verbatim, translated into the target wire, dropped with its
     reason, or unrepresentable (the hop failed honestly rather
     than dropping the state silently). "" renders nothing: an
     attempt that carried no reasoning state has no handoff. */
  function reasoningLabel(at){
    var r = at.reasoning || "";
    if(!r) return "";
    return "reasoning: " + r;
  }
  /* Reasoning-effort label for one trace attempt (CHECKLIST
     255-256): the effort that served this hop — "" renders
     nothing: an attempt that ran at no explicit effort has no
     effort to show. */
  function effortLabel(at){
    var e = at.effort || "";
    if(!e) return "";
    return "effort: " + e;
  }
  /* Whether the tier's effort was forwarded to the upstream, and
     with what value (CHECKLIST 285-286, Vertex 303-304): the trace attempt's
     effort_forwarding label, rendered verbatim — it already names
     the wire's own field ("forwarded:thinking.budget_tokens=1024",
     "forwarded:thinkingConfig.thinkingBudget=1024" for Gemini and Vertex)
     or the honest reason it was not sent
     ("not-forwarded:no-operator-budget-table",
     "not-forwarded:no-effort-control"). "" renders nothing: an
     attempt that ran at no explicit effort had nothing to
     forward. */
  function effortForwardingLabel(at){
    var f = at.effort_forwarding || "";
    if(!f) return "";
    return f;
  }
  /* Forced-reasoning policy (CHECKLIST 311-312): the trace
     attempt's effort_policy label, rendered verbatim — it
     already names the winner and the policy
     ("forced:high:policy:auto/coding",
     "client-override:low:policy:model-b"). "" renders nothing:
     no policy matched this attempt. */
  function effortPolicyLabel(at){
    var p = at.effort_policy || "";
    if(!p) return "";
    return p;
  }
  /* Hedge role of one trace attempt (CHECKLIST 191): when hedging
     was ARMED for this request, the successful attempt is the
     winner of the race and every hedged_cancelled attempt is a
     loser — rendered per row so the operator can see who won and
     who lost, not just that a hedge existed. Derived only from the
     request's real hedge decision and the attempt's real outcome;
     anything else renders nothing. */
  function hedgeRoleLabel(at){
    if(traceHedge !== "armed") return "";
    if(at.outcome === "success") return "hedge winner — served after winning the race";
    if(at.outcome === "hedged_cancelled") return "hedge loser — lost the race";
    return "";
  }
  function renderTraceInto(el){
    if(!el) return;
    el.innerHTML = "";
    if(traceState === "unavailable"){
      var un = document.createElement("div");
      un.className = "feed-empty";
      un.textContent = "Route trace unavailable — the router feed could not be reached.";
      el.appendChild(un);
      return;
    }
    if(!traceAttempts.length){
      /* A rejected contract publishes a trace with no attempts:
         show the rejection, not the "no requests yet" line. */
      if(traceContract && traceContract.error){
        var rej = document.createElement("div");
        rej.className = "feed-empty";
        rej.style.textAlign = "left";
        rej.style.color = "var(--red)";
        rej.textContent = "Routing contract rejected: " + traceContract.error;
        el.appendChild(rej);
        return;
      }
      var empty = document.createElement("div");
      empty.className = "feed-empty";
      empty.textContent = "No requests yet — trace appears after the first request.";
      el.appendChild(empty);
      return;
    }
    traceAttempts.forEach(function(at){
      var row = document.createElement("div"); row.className = "feed-row";
      var pr = prereadLabel(at);
      var raLabel = retryAfterLabel(at);
      var termLabel = terminalLabel(at);
      var rsLabel = reasoningLabel(at);
      var rgLabel = regionLabel(at);
      var stepLabel = regionStepLabel(at);
      var effLabel = effortLabel(at);
      var fwdLabel = effortForwardingLabel(at);
      var polLabel = effortPolicyLabel(at);
      var hedgeLabel = hedgeRoleLabel(at);
      row.innerHTML = '<span class="dot ' + traceDotClass(at.outcome) + '"></span>' +
        '<span class="model mono" style="font-size:12.5px">' + escHtml(at.provider || "—") + ' / ' + escHtml(at.model || "—") + '</span>' +
        '<span class="to">' + traceReasonLabel(at.reason, at.outcome) + '</span>' +
        (pr ? '<span class="preread">' + escHtml(pr) + '</span>' : '') +
        (raLabel ? '<span class="retry-after">' + escHtml(raLabel) + '</span>' : '') +
        (termLabel ? '<span class="preread">' + escHtml(termLabel) + '</span>' : '') +
        (rsLabel ? '<span class="preread">' + escHtml(rsLabel) + '</span>' : '') +
        (rgLabel ? '<span class="preread">' + escHtml(rgLabel) + '</span>' : '') +
        (stepLabel ? '<span class="preread">' + escHtml(stepLabel) + '</span>' : '') +
        (effLabel ? '<span class="preread">' + escHtml(effLabel) + '</span>' : '') +
        (fwdLabel ? '<span class="preread">' + escHtml(fwdLabel) + '</span>' : '') +
        (polLabel ? '<span class="preread">' + escHtml(polLabel) + '</span>' : '') +
        (hedgeLabel ? '<span class="preread">' + escHtml(hedgeLabel) + '</span>' : '') +
        '<span class="lat mono">' + fmtNum(at.latency_ms) + ' ms</span>';
      el.appendChild(row);
    });
    var fit = fitSummaryLine();
    if(fit){
      var fitEl = document.createElement("div");
      fitEl.className = "feed-empty";
      fitEl.style.textAlign = "left";
      fitEl.textContent = fit;
      el.insertBefore(fitEl, el.firstChild);
    }
    /* Compression line (CHECKLIST 183-184): one line naming the
       saving on the prompt as sent. Inserted here so it sits
       under the contract block and above the tree/endpoint/fit
       lines. No line when the request was not compressed. */
    var comp = compressionSummaryLine();
    if(comp){
      var compEl = document.createElement("div");
      compEl.className = "feed-empty";
      compEl.style.textAlign = "left";
      compEl.textContent = comp;
      el.insertBefore(compEl, el.firstChild);
    }
    /* Endpoint line (CHECKLIST 171-172, 211): a non-chat trace
       names its surface and its replay exemption, so an
       embeddings or rerank trace is never mistaken for a chat
       trace with the same model. Chat ("" / "chat_completions")
       renders no line — it is the default surface. "messages"
       is the exception to the replay-exempt wording: a
       translated /v1/messages request fails over like chat, so
       its line says so instead of claiming exactly one attempt.
       A verbatim-relayed request never reaches the engine and
       so never publishes a trace at all. */
    if(traceEndpoint && traceEndpoint !== "chat_completions"){
      var epEl = document.createElement("div");
      epEl.className = "feed-empty";
      epEl.style.textAlign = "left";
      if(traceEndpoint === "messages"){
        epEl.textContent = "Endpoint: messages — Anthropic Messages dialect, translated through the engine; failover applies like chat";
      } else {
        epEl.textContent = "Endpoint: " + traceEndpoint + " — replay-exempt, exactly one attempt, never replayed";
      }
      el.insertBefore(epEl, el.firstChild);
    }
    /* Hedge line (CHECKLIST 191): what the engine decided
       about hedging for this request — armed with the real
       delay, or off because the chain order was explicit or
       the request was replay-exempt. Inserted here so it sits
       under the strategy-tree line and above the endpoint
       line. No line when no hedge decision was recorded. */
    var hedge = hedgeSummaryLine();
    if(hedge){
      var hedgeEl = document.createElement("div");
      hedgeEl.className = "feed-empty";
      hedgeEl.style.textAlign = "left";
      hedgeEl.textContent = hedge;
      el.insertBefore(hedgeEl, el.firstChild);
    }
    /* Strategy-tree path line (CHECKLIST 177): when a tree
       ordered the request, one line names the path to the leaf
       that served it. No tree means no line — an absent line
       is more honest than an invented one. */
    if(traceTreePath && traceTreePath.length){
      var treeEl = document.createElement("div");
      treeEl.className = "feed-empty";
      treeEl.style.textAlign = "left";
      treeEl.textContent = "Strategy tree: " + traceTreePath.join(" → ");
      el.insertBefore(treeEl, el.firstChild);
    }
    /* Per-request routing contract block (CHECKLIST 158): the
       summary line, then one row per excluded provider with its
       reason. Inserted last so it sits above the fit line and the
       attempts. Nothing renders when the request carried no
       contract — an absent block is more honest than an empty
       one. */
    if(traceContract){
      var excl = Array.isArray(traceContract.excluded) ? traceContract.excluded : [];
      var block = document.createElement("div");
      var html = "";
      if(traceContract.error){
        html += '<div class="feed-empty" style="text-align:left; color:var(--red)">Routing contract rejected: ' + escHtml(traceContract.error) + '</div>';
      } else {
        var summary = contractSummaryLine();
        if(summary) html += '<div class="feed-empty" style="text-align:left">' + escHtml(summary) + '</div>';
      }
      excl.forEach(function(x){
        html += '<div class="feed-row"><span class="dot grey"></span>' +
          '<span class="model mono" style="font-size:12.5px">' + escHtml(x.provider || "—") + '</span>' +
          '<span class="to">excluded — ' + exclusionReasonLabel(x.reason) + '</span></div>';
      });
      if(html){
        block.innerHTML = html;
        el.insertBefore(block, el.firstChild);
      }
    }
  }
  function renderTraces(){
    renderTraceInto($("#liveTrace"));
    renderTraceInto($("#logTrace"));
  }
  function loadTrace(){
    fetch("/dashboard/trace").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      traceState = "live";
      traceAttempts = Array.isArray(d.attempts) ? d.attempts : [];
      traceFit = d.context_fit || null;
      traceContract = d.contract || null;
      traceEndpoint = d.endpoint || "";
      traceTreePath = Array.isArray(d.strategy_tree_path) ? d.strategy_tree_path : null;
      traceHedge = d.hedge || "";
      traceHedgeDelayMs = d.hedge_delay_ms || 0;
      traceCompression = d.compression || null;

  renderTraces();
    }).catch(function(){ traceState = "unavailable"; renderTraces(); /* keep the honest empty state */ });
  }
  /* Reasoning replay counters (CHECKLIST 163-164, GET
     /dashboard/reasoning): counts only — entries stored, captures,
     restores (hits), replays (injected), misses, evictions. The
     store is in-memory, so a restart resets every counter to zero;
     the empty state says so by showing no captures at all, never
     invented figures. Reasoning content is never served by this
     feed and never rendered here. */
  /* Region-aware failover counts for the Live Routing card
     (CHECKLIST 257-258, GET /dashboard/guardrails): the same
     failover_257 block the Settings → Security renders in full —
     here as one line, refreshed with the live feed. Zero until
     a step happens, never invented; a failed fetch keeps the
     honest empty state. */
  function loadRegionFailover(){
    fetch("/dashboard/guardrails").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var el = $("#liveRegionFailover"); if(!el) return;
      var fr = (d && d.failover_257) || null;
      var cross = fr ? Number(fr.cross_region || 0) : 0;
      var equiv = fr ? Number(fr.equivalent_model || 0) : 0;
      var self = fr ? Number(fr.self_hosted || 0) : 0;
      if(!cross && !equiv && !self){
        el.textContent = "No region-aware failovers yet.";
        return;
      }
      el.textContent = cross + " cross-region · " + equiv + " equivalent-model · " + self + " self-hosted";
    }).catch(function(){ var el = $("#liveRegionFailover"); if(el) el.textContent = "Failover counts unavailable — feed unreachable."; });
  }
  function loadReasoning(){
    fetch("/dashboard/reasoning").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var el = $("#reasoningStats"); if(!el) return;
      var caps = Number(d.captures || 0), hits = Number(d.hits || 0), inj = Number(d.injected || 0);
      var miss = Number(d.misses || 0), ev = Number(d.evicted || 0), ent = Number(d.entries || 0);
      if(!caps && !hits && !inj && !miss && !ev){
        el.textContent = "No reasoning captured yet.";
        return;
      }
      el.textContent = ent + " stored · " + caps + " captured · " + hits + " restored · " + inj + " replayed · " + miss + " missed · " + ev + " evicted — reasoning content is never shown, only counts.";
    }).catch(function(){ var el = $("#reasoningStats"); if(el) el.textContent = "Reasoning counters unavailable — feed unreachable."; });
  }
  /* ---------- Stream lifetime: live cap + kill count (CHECKLIST 255-256) ---------- */
  /* Every value comes from GET /dashboard/stream-lifetime — the
     effective cap the engine enforces (30 minutes by default) and
     how many streams it has terminated since this process started.
     It refreshes on the same cycle as the Live routing feed. A
     disabled cap reports honestly as disabled, never as a 30-minute
     cap that is not enforced. */
  function loadStreamLifetime(){
    var host = $("#streamLifetimeLine"); if(!host) return;
    fetch("/dashboard/stream-lifetime").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      if(!d || !d.enabled){ host.textContent = "Stream lifetime cap: disabled."; return; }
      host.textContent = "Stream lifetime cap: " + (d.max_lifetime || "—") + " · killed at cap: " + fmtNum(d.killed_total || 0);
    }).catch(function(){ host.textContent = "Stream lifetime cap: unavailable — the feed could not be reached."; });
  }
      /* Responses feed (CHECKLIST 169-170, GET /dashboard/responses):
     recent response ids with model, status, previous id (the
     continuation chain) and serving provider — identifiers and
     counts only, never input or output text. The Live Routing
     card shows the latest response; the Logs section lists the
     recent ones. Empty before any create; a failed fetch says
     the feed is unavailable. Restored records (CHECKLIST
     315-316) load from responses.json at startup; the stats
     line names how many, so a restart is visible. */
  function fmtRespClock(sec){
    if(!sec) return "—";
    var d = new Date(Number(sec) * 1000);
    if(isNaN(d.getTime())) return "—";
    return d.toLocaleTimeString("en-GB", { hour:"2-digit", minute:"2-digit", second:"2-digit" });
  }
  function loadResponses(){
    loadResponsesTree(); /* same refresh cycle: the tree is the same responses, nested */
    fetch("/dashboard/responses").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var list = Array.isArray(d.responses) ? d.responses : [];
      var stats = $("#responsesStats");
      if(stats){
        if(!list.length){
          stats.textContent = "No responses yet. Session token cap: " + (d.session_token_cap ? d.session_token_cap + " tokens" : "unset (counting only)") + ".";
        } else {
          var latest = list[0];
          var chain = latest.previous_response_id ? ("continuation of " + latest.previous_response_id) : "new conversation";
          stats.textContent = latest.id + " · " + (latest.model || "—") + " · " + (latest.status || "—") + " · via " + (latest.provider || "—") + " · " + chain +
            " — " + (d.created || 0) + " created · " + (d.continuations || 0) + " continuations · " + (d.stored || 0) + " stored · " +
            (d.session_admission_refused || 0) + " session turns refused (cap " + (d.session_token_cap ? d.session_token_cap + " tokens" : "unset, counting only") + ") · " + (d.stripped_tool_calls || 0) + " delivered tool calls stripped on fallback." +
            (d.restored ? " · " + d.restored + " restored after restart." : "");
        }
      }
      var body = $("#responsesBody");
      if(body){
        body.innerHTML = "";
        list.forEach(function(r){
          var tr = document.createElement("tr");
          tr.innerHTML = '<td class="mono">' + escHtml(fmtRespClock(r.created_at)) + '</td>' +
            '<td class="mono">' + escHtml(r.id || "—") + '</td>' +
            '<td class="mono">' + escHtml(r.model || "—") + '</td>' +
            '<td class="mono">' + escHtml(r.provider || "—") + '</td>' +
            '<td class="mono">' + escHtml(r.previous_response_id || "—") + '</td>' +
            '<td>' + escHtml(r.status || "—") + (r.stream ? " · stream" : "") + '</td>' +
            '<td class="mono">' + fmtNum(r.session_tokens || 0) + '</td>' +
            '<td><button class="mini-btn" data-resp-id="' + escHtml(r.id || "") + '" aria-label="Delete response ' + escHtml(r.id || "") + '">Delete</button></td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#responsesEmpty");
      if(empty) empty.style.display = list.length ? "none" : "block";
    }).catch(function(){
      var el = $("#responsesStats");
      if(el) el.textContent = "Responses feed unavailable — the router feed could not be reached.";
    });
  }
  /* Response tree (CHECKLIST 237-238, GET /dashboard/responses/tree):
     roots with their branches nested (parent → children), ids and
     serving facts only — never input or output text. A node whose
     parent is gone (deleted, evicted, or pre-tree) renders as a
     root flagged "(parent deleted)". Empty before any branched
     response exists; a failed fetch says the feed is unavailable. */
  function renderRespTreeNode(node, depth){
    var li = document.createElement("li");
    li.style.margin = "4px 0";
    li.style.paddingLeft = depth ? "18px" : "0";
    if(depth) li.style.borderLeft = "1px solid var(--border)";
    var line = document.createElement("div");
    var label = (node.id || "—") + " · " + (node.model || "—") + " · " + (node.status || "—") +
      (node.provider ? " · via " + node.provider : "") + (node.stream ? " · stream" : "") +
      (node.parent_missing ? " · (parent deleted)" : "");
    line.textContent = label;
    line.className = "mono";
    li.appendChild(line);
    var kids = Array.isArray(node.children) ? node.children : [];
    if(kids.length){
      var ul = document.createElement("ul");
      ul.style.listStyle = "none";
      ul.style.margin = "0";
      ul.style.padding = "0";
      kids.forEach(function(k){ ul.appendChild(renderRespTreeNode(k, depth + 1)); });
      li.appendChild(ul);
    }
    return li;
  }
  function loadResponsesTree(){
    fetch("/dashboard/responses/tree").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var roots = Array.isArray(d.roots) ? d.roots : [];
      var stats = $("#responsesTreeStats");
      if(stats){
        if(!roots.length && !Number(d.total || 0)){
          stats.textContent = "No branched responses yet — create a response, then two more.";
        } else {
          stats.textContent = (d.total || 0) + " response" + (Number(d.total) === 1 ? "" : "s") + " in the tree · " + (d.branched || 0) + " branched · " + roots.length + " root" + (roots.length === 1 ? "" : "s") + ".";
        }
      }
      var ul = $("#responsesTree");
      if(ul){
        ul.innerHTML = "";
        roots.forEach(function(n){ ul.appendChild(renderRespTreeNode(n, 0)); });
      }
    }).catch(function(){
      var el = $("#responsesTreeStats");
      if(el) el.textContent = "Response tree unavailable — the router feed could not be reached.";
    });
  }
  /* Responses delete (CHECKLIST 204): each row's Delete button
     calls DELETE /v1/responses/{id} with the gateway key typed in
     the Responses card (never stored, never sent anywhere else);
     the list refreshes on success, and a later continuation of the
     deleted id answers 404. The list itself is the paginated
     GET /v1/responses feed (newest first) via /dashboard/responses. */
  function deleteResponse(id){
    var keyEl = $("#responsesKey");
    var msg = $("#responsesDeleteMsg");
    var key = keyEl ? keyEl.value : "";
    if(!id) return;
    if(!key){
      if(msg) msg.textContent = "Enter your gateway key above to delete a response.";
      return;
    }
    if(msg) msg.textContent = "Deleting " + id + "…";
    fetch("/v1/responses/" + encodeURIComponent(id), { method: "DELETE", headers: { "Authorization": "Bearer " + key } }).then(function(r){
      if(r.status === 401){ throw new Error("Gateway key rejected (401) — check the key and try again."); }
      if(r.status === 404){ throw new Error("Already gone (404) — that response no longer exists."); }
      if(!r.ok){ throw new Error("Delete failed (HTTP " + r.status + ")."); }
      return r.json();
    }).then(function(d){
      if(msg) msg.textContent = "Deleted " + (d.id || id) + " — continuations of it will now answer 404.";
      loadResponses();
    }).catch(function(e){
      if(msg) msg.textContent = e.message || "Delete failed — the router feed could not be reached.";
    });
  }
  document.addEventListener("click", function(ev){
    var btn = ev.target && ev.target.closest ? ev.target.closest("[data-resp-id]") : null;
    if(!btn) return;
    deleteResponse(btn.getAttribute("data-resp-id"));
  });
  renderTraces();

  /* ---------- Overview: live KPIs + traffic (GET /dashboard/overview) ---------- */
  /* Every number here comes from GET /dashboard/overview — range-
     limited KPIs from the ledger (requests, tokens, spend, hourly /
     daily buckets) plus since-start latency percentiles and cache
     counters from the recorder. The "vs previous period" pills
     compare against the previous equal-length window from the same
     ledger. Before any traffic the KPIs read 0, the chart is empty
     and the page says so — nothing is pre-filled. */
  var overviewRange = "24h";
  var overviewState = "loading"; /* loading | live | unavailable */
  var lastOverview = null; /* last GET /dashboard/overview body, for the KPI cards */
  var liveStrategyName = ""; /* global strategy name from GET /dashboard/strategies */
  /* The four Overview KPI cards (CHECKLIST 295): providers
     connected, models live, requests today, routing status —
     numbers + status chips only, zero paragraphs. Providers and
     models come from their live feeds; requests from the last
     overview feed; routing status from the live strategy feed.
     Re-rendered whenever any of those feeds lands, so no card
     waits on a feed it does not depend on. Tokens, latency and
     spend still live in the Traffic / Token mix / Costs cards. */
  function renderOverviewCards(){
    var live = 0, i;
    for(i = 0; i < providers.length; i++){ if(providers[i].connected) live++; }
    var provEl = $('[data-kpi="prov"]'); if(provEl) provEl.textContent = fmtNum(live) + " / " + fmtNum(providers.length);
    var provPill = $('[data-kpi="provPill"]'); if(provPill){ provPill.textContent = providers.length === 0 ? "None yet" : live + " live"; provPill.className = "pill " + (live > 0 ? "up" : "flat"); }
    var provNote = $('[data-kpi="provNote"]'); if(provNote) provNote.textContent = providers.length === 0 ? "Add a provider to begin" : "of " + fmtNum(providers.length) + " configured";
    var modEl = $('[data-kpi="mod"]'); if(modEl) modEl.textContent = fmtNum(models.length);
    var modPill = $('[data-kpi="modPill"]'); if(modPill){ modPill.textContent = models.length === 0 ? "None yet" : "Live"; modPill.className = "pill " + (models.length > 0 ? "up" : "flat"); }
    var modNote = $('[data-kpi="modNote"]'); if(modNote) modNote.textContent = models.length === 0 ? "No connected providers" : "from connected providers";
    if(lastOverview){
      var d = lastOverview;
      var reqEl = $('[data-kpi="req"]'); if(reqEl) reqEl.textContent = fmtNum(d.requests);
      setPill('[data-kpi="reqPill"]', changePill(d.requests, d.prev_requests));
      var reqNote = $('[data-kpi="reqNote"]'); if(reqNote) reqNote.textContent = d.requests === 0 && d.prev_requests === 0
        ? "No requests in this period yet"
        : "vs " + fmtNum(d.prev_requests) + " in previous period · " + fmtNum(d.ok) + " ok · " + fmtNum(d.errors) + " errors";
      var reqLabel = $("#kpiReqLabel"); if(reqLabel) reqLabel.textContent = overviewRange === "24h" ? "Requests today" : "Requests · " + (overviewRange === "7d" ? "7 days" : "30 days");
    }
    var routeEl = $('[data-kpi="route"]'); if(routeEl) routeEl.textContent = liveStrategyName || "—";
    var routePill = $('[data-kpi="routePill"]'); if(routePill){ routePill.textContent = overviewState === "live" ? (live > 0 ? "Live" : "No providers") : "Feed down"; routePill.className = "pill " + ((overviewState === "live" && live > 0) ? "up" : "flat"); }
    var routeNote = $('[data-kpi="routeNote"]'); if(routeNote) routeNote.textContent = overviewState === "live" ? "global strategy" : "overview feed unreachable";
  }
  function fmtTokens(n){
    n = Number(n || 0);
    if(n >= 1000000) return (n / 1000000).toFixed(1).replace(/\.0$/, "") + "M";
    if(n >= 1000) return (n / 1000).toFixed(1).replace(/\.0$/, "") + "K";
    return String(n);
  }
  function fmtMoney2(v){ return "$" + Number(v || 0).toFixed(2); }
  function fmtLatency(v){
    v = Number(v || 0);
    if(v <= 0) return "—";
    return (v >= 100 ? Math.round(v) : v.toFixed(1)) + " ms";
  }
  function changePill(cur, prev){
    /* Returns {text, cls} for a "vs previous period" pill, or null
       when there is no previous window to compare against. */
    if(!prev || prev <= 0) return null;
    var pct = (cur - prev) / prev * 100;
    var sign = pct >= 0 ? "↑ " : "↓ ";
    return { text: sign + Math.abs(pct).toFixed(1) + "%", cls: pct >= 0 ? "up" : "flat" };
  }
  function setPill(sel, pill){
    var el = $(sel); if(!el) return;
    if(!pill){ el.textContent = "—"; el.className = "pill flat"; return; }
    el.textContent = pill.text;
    el.className = "pill " + pill.cls;
  }
  function smoothPath(pts){
    if(pts.length < 3) return "M" + pts.map(function(p){ return p[0] + " " + p[1]; }).join(" L");
    var d = "M" + pts[0][0] + " " + pts[0][1];
    for(var i = 0; i < pts.length - 1; i++){
      var p0 = pts[Math.max(0, i-1)], p1 = pts[i], p2 = pts[i+1], p3 = pts[Math.min(pts.length-1, i+2)];
      var c1x = p1[0] + (p2[0]-p0[0])/6, c1y = p1[1] + (p2[1]-p0[1])/6;
      var c2x = p2[0] - (p3[0]-p1[0])/6, c2y = p2[1] - (p3[1]-p1[1])/6;
      d += " C" + c1x.toFixed(1) + " " + c1y.toFixed(1) + " " + c2x.toFixed(1) + " " + c2y.toFixed(1) + " " + p2[0] + " " + p2[1];
    }
    return d;
  }
  function sparkPath(values){
    /* Tiny sparkline for a KPI card: a plain polyline over the same
       buckets, scaled to the 220×30 viewBox. Empty when no data. */
    var max = 0;
    values.forEach(function(v){ if(v > max) max = v; });
    if(!max || values.length < 2) return "";
    var pts = values.map(function(v, i){
      var x = (values.length === 1 ? 0 : i / (values.length - 1)) * 220;
      var y = 28 - (v / max) * 26;
      return Math.round(x * 10) / 10 + " " + Math.round(y * 10) / 10;
    });
    return "M" + pts.join(" L");
  }
  function setSpark(sel, values){
    var el = $(sel); if(el) el.setAttribute("d", sparkPath(values));
  }
  function drawChartLive(d){
    var buckets = Array.isArray(d.buckets) ? d.buckets : [];
    var top = 30, bottom = 195, left = 44, right = 690;
    var req = buckets.map(function(b){ return b.requests || 0; });
    var lat = buckets.map(function(b){ return b.mean_latency_ms || 0; });
    var err = buckets.map(function(b){ return b.errors || 0; });
    function fmtK(v){
      if(v >= 1000){ var s = (v / 1000).toFixed(1); return (s.slice(-2) === ".0" ? s.slice(0, -2) : s) + "k"; }
      return String(Math.round(v));
    }
    function fmtAxisMs(v){ return v >= 100 ? Math.round(v) + "ms" : v.toFixed(0) + "ms"; }
    var maxReq = 0, maxLat = 0, maxErr = 0;
    req.forEach(function(v){ if(v > maxReq) maxReq = v; });
    lat.forEach(function(v){ if(v > maxLat) maxLat = v; });
    err.forEach(function(v){ if(v > maxErr) maxErr = v; });
    var scaleReq = maxReq > 0 ? maxReq * 1.1 : 1;
    var scaleLat = maxLat > 0 ? maxLat * 1.1 : 1;
    $("#axL1").textContent = fmtK(scaleReq);
    $("#axL2").textContent = fmtK(scaleReq * 2 / 3);
    $("#axL3").textContent = fmtK(scaleReq / 3);
    $("#axR1").textContent = fmtAxisMs(scaleLat);
    $("#axR2").textContent = fmtAxisMs(scaleLat * 2 / 3);
    $("#axR3").textContent = fmtAxisMs(scaleLat / 3);
    function pts(arr, max){
      return arr.map(function(v, i){
        var x = left + (right - left) * (arr.length === 1 ? 0 : i / (arr.length - 1));
        var y = bottom - (v / max) * (bottom - top);
        return [Math.round(x * 10) / 10, Math.round(y * 10) / 10];
      });
    }
    if(!buckets.length || d.requests === 0){
      $("#chartLine").setAttribute("d", "");
      $("#chartArea").setAttribute("d", "");
      $("#chartLat").setAttribute("d", "");
      $("#chartErrBars").innerHTML = "";
      $("#chartDot").setAttribute("cx", 0);
      $("#chartDot").setAttribute("cy", 0);
    } else {
      var rp = pts(req, scaleReq);
      $("#chartLine").setAttribute("d", smoothPath(rp));
      $("#chartArea").setAttribute("d", smoothPath(rp) + " L" + right + " " + bottom + " L" + left + " " + bottom + " Z");
      $("#chartLat").setAttribute("d", smoothPath(pts(lat, scaleLat)));
      var barsG = $("#chartErrBars"); barsG.innerHTML = "";
      var bw = Math.max(6, Math.min(16, (right - left) / err.length * 0.42));
      err.forEach(function(v, i){
        if(!v) return;
        var h = Math.max(2, (v / (maxErr || 1)) * 34);
        var rect = document.createElementNS("http://www.w3.org/2000/svg", "rect");
        rect.setAttribute("x", (rp[i][0] - bw / 2).toFixed(1)); rect.setAttribute("y", (bottom - h).toFixed(1));
        rect.setAttribute("width", bw.toFixed(1)); rect.setAttribute("height", h.toFixed(1));
        rect.setAttribute("rx", 1.5);
        barsG.appendChild(rect);
      });
      var last = rp[rp.length - 1];
      var dot = $("#chartDot"); dot.setAttribute("cx", last[0]); dot.setAttribute("cy", last[1]);
    }
    var empty = $("#chartEmpty");
    if(empty) empty.style.display = (buckets.length && d.requests > 0) ? "none" : "flex";
    /* Axis labels from the real bucket start times. */
    var labels = buckets.map(function(b, i){
      var dt = new Date(b.start);
      if(overviewRange === "24h"){
        if(i % 4 !== 0 && i !== buckets.length - 1) return "";
        return dt.toLocaleTimeString("en-GB", { hour:"2-digit", minute:"2-digit" });
      }
      return dt.toLocaleDateString("en-GB", { day:"numeric", month:"short" });
    });
    $("#chartAxis").innerHTML = labels.map(function(a){ return "<span>" + (a || "") + "</span>"; }).join("");
    $("#chartSub").textContent = overviewRange === "24h"
      ? "Requests per hour · last 24 hours"
      : "Requests per day · last " + (overviewRange === "7d" ? "7 days" : "30 days");
    var mixRange = $("#tokenMixRange");
    if(mixRange) mixRange.textContent = overviewRange === "24h" ? "last 24 hours" : ("last " + overviewRange);
  }
  function drawDonut(d){
    var total = Number(d.total_tokens || 0);
    var prompt = Number(d.prompt_tokens || 0);
    var unknown = Number(d.unknown_split_tokens || 0);
    var completion = Number(d.completion_tokens || 0);
    var C = 289;
    function arc(frac){ return (frac * C).toFixed(1) + " " + C; }
    var fP = total > 0 ? prompt / total : 0;
    var fU = total > 0 ? unknown / total : 0;
    var fC = total > 0 ? completion / total : 0;
    var pEl = $("#donutPrompt"), uEl = $("#donutUnknown"), cEl = $("#donutCompletion");
    if(pEl) pEl.setAttribute("stroke-dasharray", arc(fP));
    if(uEl){ uEl.setAttribute("stroke-dasharray", arc(fU)); uEl.setAttribute("stroke-dashoffset", (-fP * C).toFixed(1)); }
    if(cEl){ cEl.setAttribute("stroke-dasharray", arc(fC)); cEl.setAttribute("stroke-dashoffset", (-(fP + fU) * C).toFixed(1)); }
    var tot = $("#donutTotal"); if(tot) tot.textContent = total > 0 ? fmtTokens(total) : "—";
    function setVal(id, val, frac){
      var el = $(id); if(el) el.textContent = val > 0 ? fmtTokens(val) : "—";
      var pct = $(id.replace("Val", "Pct")); if(pct) pct.textContent = total > 0 ? Math.round(frac * 1000) / 10 + "%" : "";
    }
    setVal("#donutPromptVal", prompt, fP);
    setVal("#donutUnknownVal", unknown, fU);
    setVal("#donutCompletionVal", completion, fC);
    var hits = Number(d.cache_hits || 0), misses = Number(d.cache_misses || 0);
    var hitsExact = Number(d.cache_hits_exact || 0), hitsSemantic = Number(d.cache_hits_semantic || 0);
    /* Gateway-cache split (CHECKLIST 187-188, 193-194): exact vs
       semantic hits from GET /dashboard/overview, live from the
       recorder. The fields are absent on an older server, so the
       split (and the model-scope + lossy-exclusion notes, which
       only the scoped server can claim) renders only when the
       server reports them — never an invented split. */
    var splitKnown = d.cache_hits_exact != null || d.cache_hits_semantic != null;
    var lookups = hits + misses;
    var rate = $("#cacheHitRate");
    if(rate) rate.textContent = lookups > 0 ? Math.round(hits / lookups * 100) + "%" : "—";
    var meter = $("#cacheHitMeter");
    if(meter) meter.style.width = (lookups > 0 ? Math.round(hits / lookups * 100) : 0) + "%";
    var note = $("#cacheNote");
    if(note){
      note.textContent = lookups > 0
        ? fmtNum(hits) + " cache hits" + (splitKnown ? " (" + fmtNum(hitsExact) + " exact · " + fmtNum(hitsSemantic) + " semantic)" : "") + " · " + fmtNum(misses) + " misses since server start." + (splitKnown ? "" : "")
        : "No cache lookups yet.";
    }
  }
  /* Prompt cache (provider-reported): totals + the ten busiest
     (provider, model) combos from GET /dashboard/overview `cache`.
     Shares are derived here from the counts the server sends —
     never invented. A window with no traffic shows the honest
     empty state; a busy combo with no cached tokens still appears
     in the table with zeros. */
  function renderPromptCache(d){
    var c = d.cache || {};
    var rangeEl = $("#promptCacheRange");
    if(rangeEl) rangeEl.textContent = overviewRange === "24h" ? "last 24 hours" : ("last " + overviewRange);
    var stats = $("#promptCacheStats");
    var combos = Array.isArray(c.combos) ? c.combos : [];
    var nReq = Number(d.requests || 0);
    var nWith = Number(c.requests_with_cached_tokens || 0);
    var nCached = Number(c.cached_tokens || 0);
    var nPrompt = Number(c.prompt_tokens || 0);
    var nWrite = Number(c.cache_write_tokens || 0);
    if(stats){
      if(nReq === 0){
        stats.textContent = "No requests in this period yet.";
      } else {
        var reqShare = Math.round(nWith / nReq * 1000) / 10;
        var tokShare = nPrompt > 0 ? Math.round(nCached / nPrompt * 1000) / 10 : 0;
        stats.textContent = fmtNum(nWith) + " of " + fmtNum(nReq) + " requests reported cached tokens (" + reqShare + "%) · " +
          fmtNum(nCached) + " cached input tokens (" + tokShare + "% of prompt tokens)" +
          (nWrite > 0 ? " · " + fmtNum(nWrite) + " cache-write tokens reported" : "");
      }
    }
    /* Prompt-cache economics (CHECKLIST 146): window totals at the
       operator-configured prices. A null leg is unpriced and shows
       "—", never an estimated price; the write cost is the exact
       tier-priced number when the feed carries it, else the
       1.25–2.5x input-price band, labelled as an estimate. */
    var econ = $("#promptCacheEcon");
    if(econ){
      if(nReq === 0){
        econ.textContent = "";
      } else if(c.cached_read_cost_usd == null && c.full_input_cost_usd == null && c.cache_write_cost_usd == null && c.cache_write_cost_low_usd == null){
        econ.textContent = "No prices configured for these combos — cache economics unknown, never estimated.";
      } else {
        var parts = [];
        if(c.cached_read_cost_usd != null) parts.push("cached reads cost " + fmtMoney4(c.cached_read_cost_usd) + " at configured cached prices");
        if(c.full_input_cost_usd != null) parts.push(fmtMoney4(c.full_input_cost_usd) + " at full input price for the same tokens");
        if(c.cache_write_cost_usd != null) parts.push("cache writes cost " + fmtMoney4(c.cache_write_cost_usd));
        else if(c.cache_write_cost_low_usd != null && c.cache_write_cost_high_usd != null) parts.push("cache writes est. " + fmtMoney4(c.cache_write_cost_low_usd) + "–" + fmtMoney4(c.cache_write_cost_high_usd) + " (1.25–2.5× input price)");
        econ.textContent = parts.join(" · ") + ".";
      }
    }
    /* Local-vs-reported token reconciliation (CHECKLIST 145):
       how many successful attempts carried both a local estimate
       and a provider-reported count, how many diverged materially,
       and the most recent divergence. The provider's number is
       always kept — a divergence is a flag, never a correction. */
    var recon = $("#tokenReconNote");
    if(recon){
      var tc = d.token_counts || {};
      var compared = Number(tc.compared || 0), diverged = Number(tc.diverged || 0);
      if(compared === 0){
        recon.textContent = "";
      } else {
        var msg = "Local token counts: " + fmtNum(compared) + " compared against provider-reported counts · " + fmtNum(diverged) + " diverged materially";
        if(tc.last_divergence){
          var last = tc.last_divergence;
          msg += " · latest: " + (last.provider || "—") + " / " + (last.model || "—") + " — local " + fmtNum(last.local_tokens) + " vs reported " + fmtNum(last.reported_tokens);
        }
        msg += " (provider's number is kept).";
        recon.textContent = msg;
      }
    }
    var body = $("#promptCacheBody");
    if(body){
      body.innerHTML = "";
      combos.forEach(function(cb){
        var reqs = Number(cb.requests || 0);
        var withC = Number(cb.requests_with_cached_tokens || 0);
        var tokC = Number(cb.cached_tokens || 0);
        var prompt = Number(cb.prompt_tokens || 0);
        var reqPct = reqs > 0 ? Math.round(withC / reqs * 1000) / 10 + "%" : "—";
        var tokPct = prompt > 0 ? Math.round(tokC / prompt * 1000) / 10 + "%" : "—";
        var writeToks = Number(cb.cache_write_tokens || 0);
        var readCost = cb.cached_read_cost_usd != null ? fmtMoney4(cb.cached_read_cost_usd) : "—";
        var fullCost = cb.full_input_cost_usd != null ? fmtMoney4(cb.full_input_cost_usd) : "—";
        var writeCost = cb.cache_write_cost_usd != null ? fmtMoney4(cb.cache_write_cost_usd)
          : (cb.cache_write_cost_low_usd != null && cb.cache_write_cost_high_usd != null)
          ? "est. " + fmtMoney4(cb.cache_write_cost_low_usd) + "–" + fmtMoney4(cb.cache_write_cost_high_usd) : "—";
        var tr = document.createElement("tr");
        tr.innerHTML = '<td style="color:var(--text-2)">' + escHtml(cb.provider || "—") + '</td>' +
          '<td><span class="mono" style="font-size:12.5px">' + escHtml(cb.model || "—") + '</span></td>' +
          '<td class="num">' + fmtNum(reqs) + '</td>' +
          '<td class="num">' + fmtNum(withC) + ' (' + reqPct + ')</td>' +
          '<td class="num">' + fmtNum(tokC) + '</td>' +
          '<td class="num">' + tokPct + '</td>' +
          '<td class="num">' + (writeToks > 0 ? fmtNum(writeToks) : "—") + '</td>' +
          '<td class="num">' + readCost + '</td>' +
          '<td class="num">' + fullCost + '</td>' +
          '<td class="num">' + writeCost + '</td>';
        body.appendChild(tr);
      });
    }
    var empty = $("#promptCacheEmpty");
    if(empty) empty.style.display = combos.length ? "none" : "block";
  }
  function applyOverview(d){
    overviewState = "live";
    var state = $("#overviewFeedState");
    if(state) state.textContent = "Live · updated just now";
    var dateEl = $("#overviewDate");
    if(dateEl) dateEl.textContent = new Date().toLocaleDateString("en-GB", { weekday:"long", day:"numeric", month:"long", year:"numeric" }) + " · Local instance";
    lastOverview = d;
    renderOverviewCards();
    /* Spend for the selected range only (M10-1): priced spend from
       this same overview feed — never side-by-side 1D/7D/30D, and no
       avg cost/req (no feed supplies one). Unpriced rows record $0,
       so this is a lower bound, labelled as such. */
    var spendEl = $("#overviewSpend");
    if(spendEl) spendEl.textContent = "Spend · " + fmtMoney2(d.cost_usd || 0) + " priced · " + (overviewRange === "24h" ? "last 24 hours" : ("last " + overviewRange)) + " (unpriced usage not included)";
    /* Recovered panics (CHECKLIST 166): the real count from the
       recorder, since server start — an honest zero when none.
       A panic in a provider client, chunk converter or hook ends
       that request with a terminal error instead of killing the
       gateway; the count is what the server counted. */
    var panics = Number(d.panics_since_start || 0);
    var pc = $("#panicCount");
    if(pc) pc.textContent = fmtNum(panics);
    var pn = $("#panicNote");
    if(pn) pn.textContent = panics === 0
      ? "No panics recovered since start."
      : "Recovered panics on the request/stream path.";
    /* Compression window totals (CHECKLIST 183-184): successful
       attempts that carried a compression saving in this period,
       and the local-estimate tokens saved across them. Honest
       zeros before any compressed request. */
    var comp = d.compression || {};
    var compReqs = Number(comp.requests_with_compression || 0);
    var compSaved = Number(comp.tokens_saved || 0);
    var cs = $("#compressionSummary");
    if(cs) cs.textContent = compReqs === 0
      ? "No requests used compression in this period yet."
      : fmtNum(compReqs) + " request" + (compReqs === 1 ? "" : "s") + " compressed in this period · " + fmtNum(compSaved) + " prompt tokens saved (local estimate).";
    drawChartLive(d);
    drawDonut(d);
    renderPromptCache(d);
  }
  /* System metrics (M10-1): live process numbers from
     GET /dashboard/memstats (heap, RSS, GC CPU share, goroutines,
     uptime) plus the recorded run from GET /dashboard/benchmark.
     No feed reports live host CPU % or host memory, so the host
     line is never filled in — it stays "No data yet". */
  function loadOverviewSysMetrics(){
    fetch("/dashboard/memstats").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var cpu = $("#sysCpuVal");
      if(cpu) cpu.textContent = (d.gc_cpu_fraction != null ? (d.gc_cpu_fraction * 100).toFixed(1) + "% GC" : "—");
      var mem = $("#sysMemVal");
      if(mem) mem.textContent = (d.heap_alloc_mib != null ? d.heap_alloc_mib.toFixed(1) + " MiB heap" : "—") + (d.rss_available ? " · " + d.rss_mib.toFixed(1) + " MiB RSS" : " · RSS unavailable");
      var proc = $("#sysProcVal");
      if(proc) proc.textContent = fmtNum(d.goroutines || 0) + " goroutines · uptime " + Math.round(d.uptime_seconds || 0) + "s · " + (d.go_version || "");
    }).catch(function(){
      var cpu = $("#sysCpuVal"); if(cpu) cpu.textContent = "Feed unavailable";
      var mem = $("#sysMemVal"); if(mem) mem.textContent = "Feed unavailable";
      var proc = $("#sysProcVal"); if(proc) proc.textContent = "Feed unavailable";
    });
    fetch("/dashboard/benchmark").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var el = $("#sysBenchVal"); if(!el) return;
      if(!d.recorded){ el.textContent = "No benchmark run recorded yet."; return; }
      var p = (d.passes && d.passes[0]) || null;
      el.textContent = "Recorded run " + (d.date || "unknown date") + " · " + (d.rig_cpus || "?") + " CPUs" +
        (p ? " · added latency p50 " + p.added_latency_p50_ms.toFixed(3) + " ms · " + Math.round(p.rps_ok).toLocaleString("en-US") + " RPS" : "") +
        " · idle " + (d.idle_mb != null ? d.idle_mb.toFixed(1) + " MB" : "—");
    }).catch(function(){ var el = $("#sysBenchVal"); if(el) el.textContent = "Benchmark feed unavailable."; });
  }
  /* Provider quota (M10-1): live pools from GET /dashboard/quota-pools,
     read-only here — pools are managed in Costs (M10-6). */
  function loadOverviewQuota(){
    fetch("/dashboard/quota-pools").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var body = $("#quotaPoolsBody"); var empty = $("#quotaPoolsEmpty");
      var pools = (d && Array.isArray(d.pools)) ? d.pools : [];
      if(!pools.length){
        if(body) body.textContent = "No quota pools configured.";
        if(empty) empty.style.display = "block";
        return;
      }
      if(empty) empty.style.display = "none";
      if(!body) return;
      var html = "";
      pools.forEach(function(p){
        (p.dimensions || []).forEach(function(dim){
          var pct = Math.round((dim.used_percent || 0) * 100);
          html += '<div style="padding:6px 0"><div style="display:flex; justify-content:space-between; gap:12px"><span>' + escHtml(p.name || p.id || "pool") + " · " + escHtml(dim.unit || "") + " / " + escHtml(dim.window || "") + '</span><b style="color:var(--text)">' + fmtNum(dim.consumed || 0) + " / " + fmtNum(dim.limit || 0) + " (" + pct + "%)</b></div>" +
            '<div class="meter" style="margin-top:6px"><i style="width:' + Math.min(100, pct) + '%"></i></div></div>';
        });
      });
      body.innerHTML = html || "No quota pool dimensions configured.";
    }).catch(function(){
      var body = $("#quotaPoolsBody"); if(body) body.textContent = "Quota feed unavailable — check the router and reload.";
    });
  }
  function loadOverview(){
    loadOverviewSysMetrics(); loadOverviewQuota();
    fetch("/dashboard/overview?range=" + encodeURIComponent(overviewRange)).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyOverview(d);
    }).catch(function(){
      overviewState = "unavailable";
      var state = $("#overviewFeedState");
      if(state) state.textContent = "Overview feed unavailable — check the router and reload.";
      renderOverviewCards();
    });
  }
  loadOverview();
  loadLiveStrategy();
  /* Quick-start show/hide (M10-1): default shown. */
  var qsToggle = $("#qsToggle");
  if(qsToggle) qsToggle.addEventListener("click", function(){
    var body = $("#quickStartBody"); if(!body) return;
    var hidden = body.style.display === "none";
    body.style.display = hidden ? "" : "none";
    qsToggle.setAttribute("aria-expanded", hidden ? "true" : "false");
    qsToggle.textContent = hidden ? "Hide" : "Show";
  });
  $$("#rangeSeg button").forEach(function(b){
    b.addEventListener("click", function(){
      $$("#rangeSeg button").forEach(function(x){ x.classList.remove("on"); });
      b.classList.add("on"); overviewRange = b.getAttribute("data-range"); loadOverview();
    });
  });
  $("#refreshBtn").addEventListener("click", function(){ loadOverview(); loadRecent(); toast("Dashboard refreshed · just now"); });

  /* ---------- Costs (M10-6): live spend roll-up (GET /dashboard/usage) ----------
     The Costs KPI row, Cost Explorer and Monthly Forecast all read
     GET /dashboard/usage — the ledger's spend/token roll-up for the
     range, failovers since start from the recorder, and the
     configured global budget cap. Spend is an estimate: a model with
     no configured price records $0, so totals are a lower bound.
     Avg cost/request and the Cost by key table are the two
     figures that do NOT come from this feed: they need
     priced_cost_usd ÷ a priced request count and the by_key
     roll-up, which only GET /api/analytics/costs carries
     (priced_cost_usd + unpriced_requests + by_key), and that
     feed is admin-scoped, so they load only when the operator
     types a gateway key and presses "Load avg cost" or
     "Load per-key costs" (see loadCostsAvg — one fetch feeds
     both). Without it the card says unavailable — never a
     divided-by-total-requests guess. The
     "cheapest route share" KPI is gone: the router does not record
     which route was cheapest per request, so it cannot be shown
     honestly. Before any traffic the KPIs read "—" and the tables
     keep their honest empty states. Quota-share pools
     (GET/POST /dashboard/quota-pools) and teams
     (GET/POST /dashboard/teams + members) live here too; their
     reads are auth-exempt, their writes need the operator key. */
  var usageRange = "30d";
  var usageColors = ["#65A30D", "#84CC16", "#737373", "#A3A3A3", "#3F6212", "#8C1D18"];
  function rangeLabel(r){ return r === "24h" ? "last 24 hours" : (r === "7d" ? "last 7 days" : "last 30 days"); }
  function loadUsage(){
    fetch("/dashboard/usage?range=" + encodeURIComponent(usageRange)).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyUsage(d);
    }).catch(function(){ /* keep the honest empty state */ });
    loadCostsKpis();
    loadCostsPools();
    loadCostsTeams();
    loadKeyBudgets();
    loadRequestBudgets();
  }

  /* ---------- Per-key rolling budgets (GET/POST /dashboard/key-budgets) ----------
     Live per-key position in the rolling 5-hour window: spent/limit,
     window reset time, and honest "unknown" where usage was never
     reported or the model has no price. No sample rows: an empty
     feed renders the empty state, and a key with no budget shows
     its window spend with "No limit" instead of an invented cap. */
  var keyBudgetRows = [];
  /* True once the GET /dashboard/key-budgets feed has arrived
     (set in applyKeyBudgets). The Keys-view D/W/M prefill only
     clears a row-less key's fields once this is true — before
     the feed arrives the fields are left alone by design. */
  var keyBudgetsLoaded = false;
  function fmtClock(ts){
    if(!ts) return "—";
    var d = new Date(ts);
    if(isNaN(d.getTime())) return "—";
    return d.toLocaleString("en-GB", { day:"numeric", month:"short", hour:"2-digit", minute:"2-digit" });
  }
  function applyKeyBudgets(d){
    var rows = (d && d.budgets) || [];
    keyBudgetRows = rows;
    keyBudgetsLoaded = true; /* the feed has arrived */
    var note = $("#keyBudgetNote");
    if(note) note.textContent = d && d.window_note ? d.window_note : "Rolling window — spend ages out, no calendar reset";
    var body = $("#keyBudgetBody"); body.innerHTML = "";
    rows.forEach(function(b){
      var tr = document.createElement("tr");
      var unknown = "";
      if((b.unknown_events || 0) > 0){
        unknown = "unknown — " + fmtNum(b.unknown_events) + " event" + (b.unknown_events === 1 ? "" : "s") + " (" + fmtTokens(b.unknown_tokens || 0) + " tokens)";
        if((b.unpriced_models || []).length) unknown += " · unpriced: " + b.unpriced_models.map(escHtml).join(", ");
      } else {
        unknown = "none";
      }
      var window = "last 5 h · ends " + fmtClock(b.window_end);
      if(b.next_rolloff) window += " · next roll-off " + fmtClock(b.next_rolloff);
      tr.innerHTML = '<td><span style="font-weight:500">' + escHtml(b.name || b.key_id) + '</span><br><span class="mono" style="font-size:11.5px; color:var(--text-2)">' + escHtml(b.key_id) + '</span></td>' +
        '<td class="num">' + (b.has_budget ? fmtMoney4(b.limit_usd) + '<br><span style="font-size:11.5px; color:var(--text-2)">' + escHtml(b.unpriced_policy) + '</span>' : "No limit") + '</td>' +
        '<td class="num">' + fmtMoney4(b.spent_usd) + '</td>' +
        '<td class="num">' + (b.has_budget ? fmtMoney4(b.remaining_usd) + (b.at_limit ? ' <span class="pill down">at limit</span>' : "") : "—") + '</td>' +
        '<td style="font-size:12.5px; color:var(--text-2)">' + escHtml(window) + '</td>' +
        '<td style="font-size:12.5px; color:var(--text-2)">' + unknown + '</td>';
      body.appendChild(tr);
    });
    var empty = $("#keyBudgetEmpty");
    if(empty) empty.style.display = rows.length ? "none" : "block";
    var sel = $("#keyBudgetKey");
    if(sel){
      var current = sel.value;
      sel.innerHTML = "";
      rows.forEach(function(b){
        var o = document.createElement("option");
        o.value = b.key_id;
        o.textContent = (b.name ? b.name + " — " : "") + b.key_id;
        sel.appendChild(o);
      });
      if(current && rows.some(function(b){ return b.key_id === current; })) sel.value = current;
      prefillKeyBudgetForm();
    }
  }
  function prefillKeyBudgetForm(){
    var sel = $("#keyBudgetKey"); if(!sel || !sel.value) return;
    var row = null;
    keyBudgetRows.forEach(function(b){ if(b.key_id === sel.value) row = b; });
    var limit = $("#keyBudgetLimit"); if(limit) limit.value = row && row.has_budget ? row.limit_usd : "";
    var pol = $("#keyBudgetPolicy"); if(pol) pol.value = row && row.unpriced_policy ? row.unpriced_policy : "fail_closed";
  }
  function loadKeyBudgets(){
    fetch("/dashboard/key-budgets").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyKeyBudgets(d);
    }).catch(function(){ /* keep the honest empty state */ });
  }
  var keyBudgetKeySel = $("#keyBudgetKey");
  if(keyBudgetKeySel) keyBudgetKeySel.addEventListener("change", prefillKeyBudgetForm);
  var keyBudgetRefresh = $("#keyBudgetRefreshBtn");
  if(keyBudgetRefresh) keyBudgetRefresh.addEventListener("click", loadKeyBudgets);
  function saveKeyBudget(del){
    var sel = $("#keyBudgetKey");
    var keyId = sel ? sel.value : "";
    if(!keyId){ toast("Pick a key first"); return; }
    var update = { key_id: keyId, delete: !!del };
    if(!del){
      var limitEl = $("#keyBudgetLimit");
      var limit = limitEl ? parseFloat(limitEl.value) : NaN;
      if(isNaN(limit) || limit < 0){ toast("Enter a limit of $0 or more"); return; }
      update.limit_usd = limit;
      var pol = $("#keyBudgetPolicy");
      update.unpriced_policy = pol ? pol.value : "fail_closed";
    } else if(!window.confirm("Delete the rolling budget for this key? The key becomes unlimited.")){
      return;
    }
    var kbHeaders = adminHeaders();
    if(!kbHeaders) return;
    fetch("/dashboard/key-budgets", {
      method: "POST",
      headers: kbHeaders,
      body: JSON.stringify(update)
    }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(){
      toast(del ? "Budget deleted — the key is unlimited now" : "Budget saved");
      loadKeyBudgets();
    }).catch(function(){
      toast("Could not save the budget — check the limit and try again");
      loadKeyBudgets();
    });
  }
  var keyBudgetSetBtn = $("#keyBudgetSetBtn");
  if(keyBudgetSetBtn) keyBudgetSetBtn.addEventListener("click", function(){ saveKeyBudget(false); });
  var keyBudgetDelBtn = $("#keyBudgetDeleteBtn");
  if(keyBudgetDelBtn) keyBudgetDelBtn.addEventListener("click", function(){ saveKeyBudget(true); });

  /* ---------- Per-request budgets (GET /dashboard/request-budgets) ----------
     Live refusals + overages for client-supplied X-Codvian-Budget caps,
     since the server started. No sample rows: an empty feed renders the
     empty state, and the summary line says so in plain words. Counts
     reset on restart (in-memory, like the coalescing counters) — the
     ledger stays the billing record. */
  function reqBudgetOutcomeLabel(outcome){
    if(outcome === "refused_pre_send") return "Refused before dialling · 402";
    if(outcome === "refused_mid_chain") return "Stopped mid-chain · strict · 402";
    if(outcome === "overage") return "Overage · served";
    return outcome || "—";
  }
  function applyRequestBudgets(d){
    var sum = $("#reqBudgetSummary");
    if(sum){
      var total = (d && d.requests_with_budget) || 0;
      if(total === 0){
        sum.textContent = "No budgeted request yet — counts reset on restart.";
      } else {
        sum.textContent = fmtNum(total) + " budgeted request" + (total === 1 ? "" : "s") + " · " +
          fmtNum((d && d.refused_pre_send) || 0) + " refused before dialling · " +
          fmtNum((d && d.refused_mid_chain) || 0) + " stopped mid-chain (strict) · " +
          fmtNum((d && d.overages) || 0) + " overage" + (((d && d.overages) || 0) === 1 ? "" : "s");
      }
    }
    var rows = (d && d.events) || [];
    var body = $("#reqBudgetBody"); body.innerHTML = "";
    rows.forEach(function(e){
      var tr = document.createElement("tr");
      var amount = "—";
      if(e.outcome === "overage" && e.actual_cost_usd != null){
        amount = "actual " + fmtMoney4(e.actual_cost_usd);
      } else if(e.estimated_cost_usd){
        amount = "est. " + fmtMoney4(e.estimated_cost_usd);
        if(e.spent_usd) amount += " · spent " + fmtMoney4(e.spent_usd);
      } else if(e.spent_usd){
        amount = "spent " + fmtMoney4(e.spent_usd);
      }
      tr.innerHTML = '<td style="font-size:12.5px; color:var(--text-2)">' + escHtml(fmtClock(e.at)) + '</td>' +
        '<td><span style="font-weight:500">' + escHtml(e.model || "—") + '</span>' +
        (e.provider ? '<br><span class="mono" style="font-size:11.5px; color:var(--text-2)">' + escHtml(e.provider) + '</span>' : "") +
        (e.strict ? ' <span class="pill flat">strict</span>' : ' <span class="pill flat">non-strict</span>') + '</td>' +
        '<td style="font-size:12.5px">' + escHtml(reqBudgetOutcomeLabel(e.outcome)) + '</td>' +
        '<td class="num">' + fmtMoney4(e.budget_usd) + '</td>' +
        '<td class="num">' + amount + '</td>';
      body.appendChild(tr);
    });
    var empty = $("#reqBudgetEmpty");
    if(empty) empty.style.display = rows.length ? "none" : "block";
  }
  function loadRequestBudgets(){
    fetch("/dashboard/request-budgets").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyRequestBudgets(d);
    }).catch(function(){ /* keep the honest empty state */ });
  }
  var reqBudgetRefresh = $("#reqBudgetRefreshBtn");
  if(reqBudgetRefresh) reqBudgetRefresh.addEventListener("click", loadRequestBudgets);
  function applyUsage(d){
    var s = d.summary || {};
    var label = rangeLabel(d.range || usageRange);
    /* Cost Explorer renders from this same payload (the selected
       range's by-provider / by-model roll-up). */
    applyCostsExplorer(d);
    var period = $("#spendPeriod"); if(period) period.textContent = label + " · since " + new Date(d.since).toLocaleDateString("en-GB", { day:"numeric", month:"short", year:"numeric" });
    var mPeriod = $("#modelSpendPeriod"); if(mPeriod) mPeriod.textContent = label;
    /* Spend by provider bars. */
    var host = $("#spendBars"); host.innerHTML = "";
    var byProv = s.by_provider || [];
    var max = 0;
    byProv.forEach(function(p){ if(p.cost_usd > max) max = p.cost_usd; });
    byProv.forEach(function(p, i){
      var row = document.createElement("div");
      row.style.cssText = "display:flex; align-items:center; gap:14px; padding:7px 0";
      row.innerHTML = '<span style="width:130px; font-size:13.5px; font-weight:500">' + escHtml(p.provider) + '</span>' +
        '<span style="flex:1"><span class="meter" style="display:block; height:8px"><i style="width:' + (max > 0 ? Math.round(p.cost_usd / max * 100) : 0) + '%; background:' + usageColors[i % usageColors.length] + '"></i></span></span>' +
        '<b class="mono" style="font-size:13px; width:64px; text-align:right">' + fmtMoney2(p.cost_usd) + '</b>';
      host.appendChild(row);
    });
    var spendEmpty = $("#spendEmpty");
    if(spendEmpty) spendEmpty.style.display = byProv.length ? "none" : "block";
    /* Spend by model table. */
    var body = $("#modelSpendBody"); body.innerHTML = "";
    var byModel = s.by_model || [];
    byModel.forEach(function(m){
      var tr = document.createElement("tr");
      tr.innerHTML = '<td><span class="mono" style="font-size:12.5px">' + escHtml(m.model) + '</span></td>' +
        '<td style="color:var(--text-2)">' + escHtml(m.provider) + '</td>' +
        '<td class="num">' + fmtNum(m.requests) + '</td>' +
        '<td class="num">' + fmtNum(m.total_tokens) + '</td>' +
        '<td class="num">' + fmtMoney2(m.cost_usd) + '</td>';
      body.appendChild(tr);
    });
    var modelEmpty = $("#modelSpendEmpty");
    if(modelEmpty) modelEmpty.style.display = byModel.length ? "none" : "block";
    /* Estimate-vs-reported token-count drift (CHECKLIST 229-230):
       per (provider, model) from live ledger rows that carry BOTH
       a provider-reported prompt count and a local estimate.
       Negative mean = the local estimate undercounts what the
       provider bills. No rows means no compared requests yet —
       the empty state says so instead of showing zeros. */
    var driftBody = $("#driftBody"); if(driftBody) driftBody.innerHTML = "";
    var drift = s.drift || [];
    drift.forEach(function(dr){
      var tr = document.createElement("tr");
      tr.innerHTML = '<td><span class="mono" style="font-size:12.5px">' + escHtml(dr.model) + '</span></td>' +
        '<td style="color:var(--text-2)">' + escHtml(dr.provider) + '</td>' +
        '<td class="num">' + fmtNum(dr.compared) + '</td>' +
        '<td class="num">' + fmtDriftPct(dr.mean_error_pct) + '</td>' +
        '<td class="num">' + fmtDriftPct(dr.mean_abs_error_pct) + '</td>' +
        '<td class="num">' + fmtDriftPct(dr.max_abs_error_pct) + '</td>';
      driftBody.appendChild(tr);
    });
    var driftEmpty = $("#driftEmpty");
    if(driftEmpty) driftEmpty.style.display = drift.length ? "none" : "block";
    var driftPeriod = $("#driftPeriod"); if(driftPeriod) driftPeriod.textContent = label + " · live ledger rows";
  }
  function fmtDriftPct(v){
    if(v === null || v === undefined || isNaN(v)) return "—";
    return (v > 0 ? "+" : "") + v.toFixed(2) + "%";
  }
  loadUsage();
  var driftRefreshBtn = $("#driftRefreshBtn");
  if(driftRefreshBtn) driftRefreshBtn.addEventListener("click", loadUsage);
  $$("#usageRangeSeg button").forEach(function(b){
    b.addEventListener("click", function(){
      $$("#usageRangeSeg button").forEach(function(x){ x.classList.remove("on"); });
      b.classList.add("on"); usageRange = b.getAttribute("data-range"); loadUsage();
    });
  });

  /* M10-6-PURE-START */
  /* Pure Costs helpers (no DOM, no fetch): extracted by
     dashboard_m10_6_test.go and run under node, so the avg-cost
     rule, the explorer top-50 + totals and the CSV builder are
     tested against the same code the dashboard runs. */
  function costsAvgPerReq(costs){
    /* Avg cost per request is computable ONLY from the analytics
       costs feed: priced_cost_usd divided by the PRICED request
       count (requests minus unpriced_requests, same window). The
       feed carries no avg-cost field, and dividing priced spend by
       TOTAL requests would understate the average (unpriced rows
       cost an unknown amount, not $0). When the split is absent
       (unpriced_requests omitted — cost_status "unknown") the
       priced count is unknown and the value is unavailable. */
    if(!costs || typeof costs.requests !== "number" || costs.requests <= 0){
      return { value: null, pricedRequests: null, reason: "no requests in this window" };
    }
    if(costs.unpriced_requests === null || costs.unpriced_requests === undefined){
      return { value: null, pricedRequests: null, reason: "the feed does not report unpriced requests, so the priced request count is unknown" };
    }
    var priced = costs.requests - costs.unpriced_requests;
    if(priced <= 0){
      return { value: null, pricedRequests: 0, reason: "no priced requests in this window" };
    }
    return { value: costs.priced_cost_usd / priced, pricedRequests: priced, reason: "" };
  }
  function costsExplorerRows(source, dimension){
    /* Top-50 explorer rows from one /dashboard/usage summary:
       provider dimension groups by_provider, model dimension
       groups by_model; sorted by cost descending, capped at 50.
       Totals are the shown rows' sums — the test asserts they equal
       the feed totals when the feed holds 50 rows or fewer. */
    var list = (dimension === "model" ? (source.by_model || []) : (source.by_provider || [])).map(function(r){
      return { label: dimension === "model" ? r.model : r.provider, provider: r.provider || "", model: r.model || "", requests: r.requests || 0, tokens: r.total_tokens || 0, cost: r.cost_usd || 0 };
    });
    list.sort(function(a, b){ return b.cost - a.cost; });
    var shown = list.slice(0, 50);
    var totals = { requests: 0, tokens: 0, cost: 0 };
    shown.forEach(function(r){ totals.requests += r.requests; totals.tokens += r.tokens; totals.cost += r.cost; });
    return { rows: shown, totalRows: list.length, totals: totals };
  }
  function costsCsvCell(v){
    var s = String(v === null || v === undefined ? "" : v);
    if(s.indexOf(",") >= 0 || s.indexOf('"') >= 0 || s.indexOf("\n") >= 0){
      return '"' + s.replace(/"/g, '""') + '"';
    }
    return s;
  }
  function costsCsv(rows, dimension){
    /* CSV of EXACTLY the shown explorer rows — nothing more.
       Columns: dimension, provider, model, requests, tokens,
       cost_usd. The model dimension repeats the provider per row;
       the provider dimension leaves model empty. */
    var lines = ["dimension,provider,model,requests,tokens,cost_usd"];
    rows.forEach(function(r){
      lines.push([costsCsvCell(dimension), costsCsvCell(r.provider), costsCsvCell(dimension === "model" ? r.model : ""), r.requests, r.tokens, Number(r.cost).toFixed(4)].join(","));
    });
    return lines.join("\n") + "\n";
  }
  function costsForecast(spend30d, now){
    /* Monthly forecast: a LABELLED linear projection, never a
       measured number. Daily rate = last-30-days spend / 30;
       estimate = daily rate × days in next calendar month. */
    if(!(spend30d > 0)){
      return { value: null, dailyRate: 0, daysNextMonth: 0, basis: "no spend in the last 30 days" };
    }
    var d = now ? new Date(now) : new Date();
    var next = new Date(d.getFullYear(), d.getMonth() + 1, 1);
    var days = new Date(next.getFullYear(), next.getMonth() + 1, 0).getDate();
    var daily = spend30d / 30;
    return { value: daily * days, dailyRate: daily, daysNextMonth: days, basis: "based on " + spend30d + " over the last 30 days" };
  }
  function costsByKeyRows(costs){
    /* By-key explorer rows from one GET /api/analytics/costs
       payload: one row per gateway key with ledger rows in the
       window (the feed's by_key), sorted by priced cost
       descending. priced_cost_usd is a LOWER BOUND when the key
       has unpriced requests — its true cost is unknown — so each
       row carries lowerBound and there is deliberately NO totals
       figure here: summing priced costs would present a lower
       bound as if it were a complete figure. A key with no rows
       is absent from by_key, never zero-filled; an empty window
       yields no rows. */
    var list = ((costs && costs.by_key) || []).map(function(k){
      return { keyId: k.gateway_key_id || "", requests: k.requests || 0, ok: k.ok || 0, tokens: k.total_tokens || 0, pricedCost: k.priced_cost_usd || 0, unpricedRequests: k.unpriced_requests || 0, lowerBound: (k.unpriced_requests || 0) > 0 };
    });
    list.sort(function(a, b){ return b.pricedCost - a.pricedCost; });
    return { rows: list };
  }
  /* M10-6-PURE-END */

  /* ---------- Costs KPI row: side-by-side Spend 1D/7D/30D (GET /dashboard/usage ×3) ----------
     Three rolling windows from the auth-exempt usage feed. The
     analytics costs feed (calendar day/week/month windows) is NOT
     used here: it is admin-scoped and the dashboard holds no stored
     key, so it cannot auto-load — the usage feed is the live source
     and the two agree on same-day data (see the M10-6 test). */
  function applyCostsKpis(day, week, month){
    function spendCard(prefix, d){
      var s = (d && d.summary) || {};
      var val = $("#" + prefix); if(val) val.textContent = fmtMoney2(s.cost_usd);
      var note = $("#" + prefix + "Note");
      if(note) note.textContent = (s.requests || 0) === 0
        ? "No spend in this period yet"
        : fmtNum(s.requests) + " requests · " + (s.by_provider || []).length + " provider" + ((s.by_provider || []).length === 1 ? "" : "s") + " · estimated, see note above";
    }
    spendCard("costSpendDay", day);
    spendCard("costSpendWeek", week);
    spendCard("costSpendMonth", month);
    var m = (month && month.summary) || {};
    var req = $("#costRequests"); if(req) req.textContent = fmtNum(m.requests);
    var reqPill = $("#costRequestsPill"); if(reqPill) reqPill.textContent = fmtNum(m.ok || 0) + " ok · " + fmtNum(m.errors || 0) + " failed";
    var reqNote = $("#costRequestsNote");
    if(reqNote) reqNote.textContent = fmtTokens(m.total_tokens) + " tokens · " + fmtNum(month ? (month.failovers_since_start || 0) : 0) + " failovers absorbed since server start";
    var act = $("#costActive"); if(act) act.textContent = fmtNum((m.by_provider || []).length) + " / " + fmtNum((m.by_model || []).length);
    var actNote = $("#costActiveNote");
    if(actNote) actNote.textContent = (m.by_provider || []).length + " provider" + ((m.by_provider || []).length === 1 ? "" : "s") + " with usage · " + (m.by_model || []).length + " model" + ((m.by_model || []).length === 1 ? "" : "s") + " with usage · last 30 days";
    /* Monthly forecast: linear projection from the last 30 days. */
    var fc = costsForecast(m.cost_usd || 0);
    var fcEl = $("#costForecast"); if(fcEl) fcEl.textContent = fc.value === null ? "—" : fmtMoney2(fc.value);
    var fcBasis = $("#costForecastBasis");
    if(fcBasis){
      fcBasis.textContent = fc.value === null
        ? "estimate from the last 30 days, not a commitment — no spend in the last 30 days, so there is nothing to project."
        : "estimate from the last 30 days, not a commitment — " + fmtMoney2(m.cost_usd || 0) + " over the last 30 days (" + fmtMoney2(fc.dailyRate) + "/day × " + fc.daysNextMonth + " days next month). Priced spend only; a lower bound.";
    }
  }
  function loadCostsKpis(){
    function get(range){
      return fetch("/dashboard/usage?range=" + range).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).catch(function(){ return null; });
    }
    Promise.all([get("24h"), get("7d"), get("30d")]).then(function(parts){
      if(parts[0] || parts[1] || parts[2]) applyCostsKpis(parts[0], parts[1], parts[2]);
    });
  }

  /* ---------- Avg cost / request (GET /api/analytics/costs, admin key) ----------
     The analytics feed is admin-scoped (guard.go): the dashboard
     holds no stored key, so this loads ONLY when the operator types
     a gateway key into the sidebar Operator key field and presses
     "Load avg cost" (or "Load per-key costs" — both buttons run
     this same single fetch). adminHeaders() reads the key once and
     clears it. Until then the card honestly says unavailable, and
     the Cost by key card keeps its pre-load note. The same
     payload also feeds the by-key table (applyCostsByKey): one
     fetch, two consumers, no second request. */
  function applyCostsAvg(d){
    applyCostsByKey(d);
    var r = costsAvgPerReq(d || {});
    var val = $("#costAvgReq");
    var pill = $("#costAvgPill");
    var note = $("#costAvgNote");
    if(r.value === null){
      if(val) val.textContent = "—";
      if(pill) pill.textContent = "unavailable";
      if(note) note.textContent = "Avg cost unavailable — " + r.reason + ".";
      return;
    }
    if(val) val.textContent = fmtMoney4(r.value);
    if(pill) pill.textContent = (d.cost_status === "complete" ? "all rows priced" : "priced rows only");
    if(note) note.textContent = "Priced " + fmtMoney2(d.priced_cost_usd) + " ÷ " + fmtNum(r.pricedRequests) + " priced requests, this calendar month (" + fmtNum(d.requests) + " total requests" + (d.unpriced_requests ? ", " + fmtNum(d.unpriced_requests) + " unpriced" : "") + "). Unpriced requests are excluded, not counted as $0." + reportedCostSuffix(d);
      }
      /* T6: reported-vs-priced reconciliation suffix. When upstreams
         reported their own costs, show that exact figure next to the
         priced-computed one; when they disagree, say so. Nothing is
         invented: both numbers come from ledger fields, and no rows
         means no suffix at all (never "$0 reported"). */
      function reportedCostSuffix(d){
        var rows = Number((d && d.reported_cost_rows) || 0);
        if(rows <= 0) return "";
        var rep = Number((d && d.reported_cost_usd) || 0);
        var delta = Number((d && d.priced_cost_usd) || 0) - rep;
        var s = " Upstream-reported billing: " + fmtMoney2(rep) + " across " + fmtNum(rows) + " row" + (rows === 1 ? "" : "s") + ".";
        if(delta > 0.0001 || delta < -0.0001){
          s += " Pricing tables vs upstream billing differ by " + fmtMoney4(delta) + " — reported figures win on their rows.";
        }
        return s;
      }
  function loadCostsAvg(){
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/api/analytics/costs?window=month", { headers: headers }).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyCostsAvg(d);
    }).catch(function(){
      var note = $("#costAvgNote");
      if(note) note.textContent = "Avg cost unavailable — the analytics feed did not answer (it needs an admin-scoped gateway key).";
    });
  }
  var costAvgLoadBtn = $("#costAvgLoadBtn");
  if(costAvgLoadBtn) costAvgLoadBtn.addEventListener("click", loadCostsAvg);

  /* ---------- Cost by key (same GET /api/analytics/costs payload as avg cost) ----------
     One row per gateway key with ledger rows in this calendar
     month, from the payload's by_key roll-up — the same single
     fetch loadCostsAvg already makes, via the same adminHeaders()
     key. No second fetch, no second auth path: the "Load per-key
     costs" button simply runs loadCostsAvg, and applyCostsAvg
     renders this table from the same payload. Priced cost is a
     lower bound where a key has unpriced requests (flagged per
     row); no combined figure is ever shown. Before the first
     load the table is empty and the note explains the key is
     needed; after a load with no rows the empty state reads
     "No key usage in this window". */
  function applyCostsByKey(d){
    var out = costsByKeyRows(d || {});
    var body = $("#costByKeyBody"); if(body) body.innerHTML = "";
    out.rows.forEach(function(r){
      var tr = document.createElement("tr");
      tr.innerHTML = '<td><span class="mono" style="font-size:12.5px">' + escHtml(r.keyId) + '</span>' + (r.lowerBound ? ' <span class="pill flat">lower bound</span>' : "") + '</td>' +
        '<td class="num">' + fmtNum(r.requests) + '</td>' +
        '<td class="num">' + fmtNum(r.tokens) + '</td>' +
        '<td class="num">' + fmtMoney4(r.pricedCost) + '</td>' +
        '<td class="num">' + fmtNum(r.unpricedRequests) + '</td>';
      if(body) body.appendChild(tr);
    });
    var empty = $("#costByKeyEmpty");
    if(empty) empty.style.display = out.rows.length ? "none" : "block";
    var period = $("#costByKeyPeriod");
    if(period) period.textContent = out.rows.length
      ? "Per-key priced spend · this calendar month · " + out.rows.length + " key" + (out.rows.length === 1 ? "" : "s")
      : "Per-key priced spend · this calendar month";
  }
  var costByKeyLoadBtn = $("#costByKeyLoadBtn");
  if(costByKeyLoadBtn) costByKeyLoadBtn.addEventListener("click", loadCostsAvg);

  /* ---------- Cost Explorer lite (same /dashboard/usage payload as the tables) ----------
     Dimension filter: provider or model. The KEY dimension lives
     in its own "Cost by key" card below, not in this table: it
     reads by_key from the same GET /api/analytics/costs call
     that loads avg cost (window=month, admin key via
     adminHeaders() — see loadCostsAvg), so there is no second
     fetch and no second auth path. Priced cost per key is a
     lower bound where the key has unpriced requests, so the
     card shows no combined figure at all.
     CSV exports exactly the shown rows (top 50, current dimension
     and range), nothing else. */
  var costsExplorerData = null;
  var costsExplorerShown = [];
  function applyCostsExplorer(d){
    costsExplorerData = d || null;
    var dimSel = $("#costExplorerDim");
    var dim = dimSel ? dimSel.value : "provider";
    var head = $("#costExplorerDimHead"); if(head) head.textContent = dim === "model" ? "Model" : "Provider";
    var per = $("#costExplorerPeriod");
    if(per) per.textContent = "Top 50 by cost · " + rangeLabel(d.range || usageRange);
    var s = (d && d.summary) || {};
    var out = costsExplorerRows(s, dim);
    costsExplorerShown = out.rows;
    var body = $("#costExplorerBody"); if(body) body.innerHTML = "";
    out.rows.forEach(function(r){
      var tr = document.createElement("tr");
      tr.innerHTML = '<td>' + (dim === "model"
        ? '<span class="mono" style="font-size:12.5px">' + escHtml(r.model) + '</span><br><span style="font-size:11.5px; color:var(--text-2)">' + escHtml(r.provider) + '</span>'
        : '<span style="font-weight:500">' + escHtml(r.provider) + '</span>') + '</td>' +
        '<td class="num">' + fmtNum(r.requests) + '</td>' +
        '<td class="num">' + fmtNum(r.tokens) + '</td>' +
        '<td class="num">' + fmtMoney2(r.cost) + '</td>';
      if(body) body.appendChild(tr);
    });
    var empty = $("#costExplorerEmpty");
    if(empty) empty.style.display = out.rows.length ? "none" : "block";
    var total = $("#costExplorerTotal");
    if(total){
      total.textContent = out.rows.length === 0
        ? "No rows in this range."
        : "Showing " + out.rows.length + " of " + out.totalRows + " · " + fmtNum(out.totals.requests) + " requests · " + fmtTokens(out.totals.tokens) + " tokens · " + fmtMoney2(out.totals.cost) + (out.totalRows > 50 ? " (top 50 only — totals cover the shown rows, not the full feed)" : " — sums to the feed total for this range.");
    }
  }
  var costExplorerDim = $("#costExplorerDim");
  if(costExplorerDim) costExplorerDim.addEventListener("change", function(){ if(costsExplorerData) applyCostsExplorer(costsExplorerData); });
  function downloadCostsCsv(){
    if(!costsExplorerShown.length){ toast("Nothing to export — no explorer rows in this range"); return; }
    var dim = $("#costExplorerDim") ? $("#costExplorerDim").value : "provider";
    var blob = new Blob([costsCsv(costsExplorerShown, dim)], { type: "text/csv" });
    var a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "cost-explorer-" + dim + "-" + usageRange + ".csv";
    document.body.appendChild(a);
    a.click();
    setTimeout(function(){ URL.revokeObjectURL(a.href); a.remove(); }, 0);
    toast("Exported " + costsExplorerShown.length + " shown rows to CSV");
  }
  var costExplorerCsvBtn = $("#costExplorerCsvBtn");
  if(costExplorerCsvBtn) costExplorerCsvBtn.addEventListener("click", downloadCostsCsv);

  /* ---------- Quota-share pools (GET/POST /dashboard/quota-pools) ---------- */
  var costsPoolRows = [];
  function applyCostsPools(d){
    var rows = (d && d.pools) || [];
    costsPoolRows = rows;
    var body = $("#costPoolsBody"); if(body) body.innerHTML = "";
    rows.forEach(function(p){
      var tr = document.createElement("tr");
      var dims = (p.dimensions || []).map(function(dim){
        var pct = Math.round((dim.used_percent || 0) * 100);
        return escHtml(dim.unit) + " · " + escHtml(dim.window) + " — " + fmtNum(dim.consumed) + " / " + fmtNum(dim.limit) + " (" + pct + "%" + (dim.next_reset_at ? ", resets " + fmtClock(dim.next_reset_at) : "") + ")";
      }).join("<br>");
      var allocs = (p.allocations || []).map(function(a){
        return escHtml(a.key_id) + " · weight " + fmtNum(a.weight) + " · " + escHtml(a.policy || "") + (a.cap_value !== null && a.cap_value !== undefined ? " · cap " + fmtNum(a.cap_value) + " " + escHtml(a.cap_unit || "") : "");
      }).join("<br>");
      var sat = 0;
      (p.dimensions || []).forEach(function(dim){ if((dim.used_percent || 0) > sat) sat = dim.used_percent || 0; });
      var saturated = sat >= (p.saturation_threshold || 0.5);
      tr.innerHTML = '<td><span style="font-weight:500">' + escHtml(p.name || p.id) + '</span><br><span class="mono" style="font-size:11.5px; color:var(--text-2)">' + escHtml(p.id) + '</span></td>' +
        '<td style="font-size:12.5px; color:var(--text-2)">' + (dims || "—") + '</td>' +
        '<td style="font-size:12.5px; color:var(--text-2)">' + (allocs || "no members") + '</td>' +
        '<td class="num">' + Math.round(sat * 100) + "%" + (saturated ? ' <span class="pill down">saturated</span>' : "") + '<br><span style="font-size:11.5px; color:var(--text-2)">threshold ' + Math.round((p.saturation_threshold || 0.5) * 100) + "%</span></td>" +
        '<td><button class="btn small" data-costs-pool-del="' + escHtml(p.id) + '">Delete</button></td>';
      if(body) body.appendChild(tr);
    });
    var empty = $("#costPoolsEmpty");
    if(empty) empty.style.display = rows.length ? "none" : "block";
    if(body) $$("[data-costs-pool-del]", body).forEach(function(b){
      b.addEventListener("click", function(){ deleteCostsPool(b.getAttribute("data-costs-pool-del")); });
    });
  }
  function loadCostsPools(){
    fetch("/dashboard/quota-pools").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyCostsPools(d);
    }).catch(function(){ /* keep the honest empty state */ });
  }
  function saveCostsPool(del){
    var idEl = $("#costPoolId");
    var id = idEl ? idEl.value.trim() : "";
    if(!id){ toast("Enter a pool id first"); return; }
    if(del && !window.confirm("Delete quota pool " + id + "? Keys in it lose their fair-share cap.")) return;
    var update = { id: id, delete: !!del };
    if(!del){
      var nameEl = $("#costPoolName");
      var name = nameEl ? nameEl.value.trim() : "";
      if(!name){ toast("Enter a pool name first"); return; }
      update.name = name;
      var satEl = $("#costPoolSat");
      if(satEl && satEl.value !== "") update.saturation_threshold = parseFloat(satEl.value);
      var unitEl = $("#costPoolUnit");
      var winEl = $("#costPoolWindow");
      var limEl = $("#costPoolLimit");
      var limit = limEl ? parseFloat(limEl.value) : NaN;
      if(isNaN(limit) || limit <= 0){ toast("Enter a dimension limit above 0"); return; }
      update.dimensions = [{ unit: unitEl ? unitEl.value : "requests", window: winEl ? winEl.value : "daily", limit: limit }];
      var keyEl = $("#costPoolKey");
      var keyId = keyEl ? keyEl.value : "";
      var wEl = $("#costPoolWeight");
      var polEl = $("#costPoolPolicy");
      if(keyId){
        update.allocations = [{ key_id: keyId, weight: wEl && wEl.value !== "" ? parseFloat(wEl.value) : 50, policy: polEl ? polEl.value : "hard" }];
      } else {
        update.allocations = [];
      }
    }
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/dashboard/quota-pools", { method: "POST", headers: headers, body: JSON.stringify(update) }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(){
      toast(del ? "Pool deleted" : "Pool saved");
      loadCostsPools();
    }).catch(function(){
      toast("Could not save the pool — check the id, limit and member key, then try again");
      loadCostsPools();
    });
  }
  function deleteCostsPool(id){
    var idEl = $("#costPoolId"); if(idEl) idEl.value = id;
    saveCostsPool(true);
  }
  var costPoolSaveBtn = $("#costPoolSaveBtn");
  if(costPoolSaveBtn) costPoolSaveBtn.addEventListener("click", function(){ saveCostsPool(false); });
  var costPoolDeleteBtn = $("#costPoolDeleteBtn");
  if(costPoolDeleteBtn) costPoolDeleteBtn.addEventListener("click", function(){ saveCostsPool(true); });
  var costPoolsRefreshBtn = $("#costPoolsRefreshBtn");
  if(costPoolsRefreshBtn) costPoolsRefreshBtn.addEventListener("click", loadCostsPools);

  /* ---------- Teams (GET/POST /dashboard/teams + members) ---------- */
  var costsTeamRows = [];
  function applyCostsTeams(d){
    var rows = (d && d.teams) || [];
    costsTeamRows = rows;
    var body = $("#costTeamsBody"); if(body) body.innerHTML = "";
    rows.forEach(function(t){
      var tr = document.createElement("tr");
      var budget = t.max_budget_usd ? fmtMoney2(t.max_budget_usd) + " / " + escHtml(t.budget_duration || "") : "No budget";
      var spent = t.max_budget_usd ? fmtMoney2(t.estimated_list_cost_usd) + " list · " + fmtMoney2(t.metered_cost_usd) + " metered" + (t.has_unpriced_usage ? " · unpriced usage" : "") : "—";
      var members = (t.members || []).map(function(m){
        return escHtml(m.key_id) + (m.requests ? " · " + fmtNum(m.requests) + " req" : "");
      }).join("<br>");
      tr.innerHTML = '<td><span style="font-weight:500">' + escHtml(t.name || t.id) + '</span><br><span class="mono" style="font-size:11.5px; color:var(--text-2)">' + escHtml(t.id) + '</span>' + (t.description ? '<br><span style="font-size:12px; color:var(--text-2)">' + escHtml(t.description) + '</span>' : "") + '</td>' +
        '<td class="num">' + budget + '</td>' +
        '<td class="num">' + spent + '</td>' +
        '<td>' + escHtml(t.status || "") + (t.exceeded ? ' <span class="pill down">exceeded</span>' : "") + '</td>' +
        '<td style="font-size:12.5px; color:var(--text-2)">' + (members || "no members") + '</td>' +
        '<td><button class="btn small" data-costs-team-del="' + escHtml(t.id) + '">Delete</button></td>';
      if(body) body.appendChild(tr);
    });
    var empty = $("#costTeamsEmpty");
    if(empty) empty.style.display = rows.length ? "none" : "block";
    var sel = $("#costTeamMemberTeam");
    if(sel){
      var current = sel.value;
      sel.innerHTML = "";
      rows.forEach(function(t){
        var o = document.createElement("option");
        o.value = t.id;
        o.textContent = (t.name ? t.name + " — " : "") + t.id;
        sel.appendChild(o);
      });
      if(current && rows.some(function(t){ return t.id === current; })) sel.value = current;
    }
    if(body) $$("[data-costs-team-del]", body).forEach(function(b){
      b.addEventListener("click", function(){ deleteCostsTeam(b.getAttribute("data-costs-team-del")); });
    });
  }
  function loadCostsTeams(){
    fetch("/dashboard/teams").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyCostsTeams(d);
    }).catch(function(){ /* keep the honest empty state */ });
  }
  function saveCostsTeam(del){
    var idEl = $("#costTeamId");
    var id = idEl ? idEl.value.trim() : "";
    if(!id){ toast("Enter a team id first"); return; }
    if(del && !window.confirm("Delete team " + id + "? Its keys become team-less; spend history is kept.")) return;
    var update = { id: id, delete: !!del };
    if(!del){
      var nameEl = $("#costTeamName");
      var name = nameEl ? nameEl.value.trim() : "";
      if(!name){ toast("Enter a team name first"); return; }
      update.name = name;
      var descEl = $("#costTeamDesc");
      if(descEl) update.description = descEl.value;
      var stEl = $("#costTeamStatus");
      if(stEl) update.status = stEl.value;
      var budEl = $("#costTeamBudget");
      var durEl = $("#costTeamDuration");
      var bud = budEl && budEl.value !== "" ? parseFloat(budEl.value) : null;
      var dur = durEl ? durEl.value : "";
      if((bud === null) !== (dur === "")){ toast("Budget and duration must be set together — set both or neither"); return; }
      if(bud !== null){
        if(isNaN(bud) || bud <= 0){ toast("Enter a budget above $0"); return; }
        update.max_budget_usd = bud;
        update.budget_duration = dur;
      }
    }
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/dashboard/teams", { method: "POST", headers: headers, body: JSON.stringify(update) }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(){
      toast(del ? "Team deleted" : "Team saved");
      loadCostsTeams();
    }).catch(function(){
      toast("Could not save the team — check the id, name and budget, then try again");
      loadCostsTeams();
    });
  }
  function deleteCostsTeam(id){
    var idEl = $("#costTeamId"); if(idEl) idEl.value = id;
    saveCostsTeam(true);
  }
  var costTeamSaveBtn = $("#costTeamSaveBtn");
  if(costTeamSaveBtn) costTeamSaveBtn.addEventListener("click", function(){ saveCostsTeam(false); });
  var costTeamDeleteBtn = $("#costTeamDeleteBtn");
  if(costTeamDeleteBtn) costTeamDeleteBtn.addEventListener("click", function(){ saveCostsTeam(true); });
  var costTeamsRefreshBtn = $("#costTeamsRefreshBtn");
  if(costTeamsRefreshBtn) costTeamsRefreshBtn.addEventListener("click", loadCostsTeams);
  function saveCostsTeamMember(unassign){
    var teamEl = $("#costTeamMemberTeam");
    var keyEl = $("#costTeamMemberKey");
    var teamId = teamEl ? teamEl.value : "";
    var keyId = keyEl ? keyEl.value : "";
    if(!teamId){ toast("Pick a team first"); return; }
    if(!keyId){ toast("Pick a key first"); return; }
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/dashboard/teams/" + encodeURIComponent(teamId) + "/members", {
      method: "POST", headers: headers,
      body: JSON.stringify({ key_id: keyId, action: unassign ? "unassign" : "assign" })
    }).then(function(r){
      if(!r.ok) throw new Error("member update failed (" + r.status + ")");
      return r.json();
    }).then(function(){
      toast(unassign ? "Key unassigned from team" : "Key assigned to team");
      loadCostsTeams();
    }).catch(function(){
      toast("Could not update the team member — the key may already belong to another team, or not be a member of this one");
      loadCostsTeams();
    });
  }
  var costTeamMemberAssignBtn = $("#costTeamMemberAssignBtn");
  if(costTeamMemberAssignBtn) costTeamMemberAssignBtn.addEventListener("click", function(){ saveCostsTeamMember(false); });
  var costTeamMemberUnassignBtn = $("#costTeamMemberUnassignBtn");
  if(costTeamMemberUnassignBtn) costTeamMemberUnassignBtn.addEventListener("click", function(){ saveCostsTeamMember(true); });

  /* ---------- Costs key selects (GET /dashboard/keys) ----------
     Pool allocations and team membership name gateway keys by id;
     the options come from the live keys feed, never typed blind. */
  function loadCostsKeys(){
    fetch("/dashboard/keys").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var keys = (d && d.keys) || [];
      [["#costPoolKey"], ["#costTeamMemberKey"]].forEach(function(pair){
        var sel = $(pair[0]);
        if(!sel) return;
        var current = sel.value;
        sel.innerHTML = "";
        keys.forEach(function(k){
          var o = document.createElement("option");
          o.value = k.id;
          o.textContent = (k.name ? k.name + " — " : "") + k.id;
          sel.appendChild(o);
        });
        if(current && keys.some(function(k){ return k.id === current; })) sel.value = current;
      });
    }).catch(function(){ /* selects stay empty; the forms say so */ });
  }
  loadCostsKeys();

  /* ---------- Benchmark: last measured bench run (GET /dashboard/benchmark) ----------
     Every number comes from the bench-results file recorded by
     scripts/bench-geekflare.sh — the feed computes the target
     verdicts server-side. No run yet means the honest empty state,
     never invented numbers; a miss is rendered as a miss. */
  function benchVerdict(met, target){
    return met ? "MET" : "MISSED · target " + target;
  }
  function loadBenchmark(){
    if(!window.fetch) return;
    loadBenchmarkHistory();
    fetch("/dashboard/benchmark").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var empty = $("#benchEmpty");
      var body = $("#benchPassBody");
      if(!d || !d.recorded){
        $("#benchLat").textContent = "—"; $("#benchLatPill").textContent = "—"; $("#benchLatNote").textContent = "No run recorded yet";
        $("#benchRps").textContent = "—"; $("#benchRpsPill").textContent = "—"; $("#benchRpsNote").textContent = "No run recorded yet";
        $("#benchMem").textContent = "—"; $("#benchMemPill").textContent = "—"; $("#benchMemNote").textContent = "No run recorded yet";
        $("#benchMeta").textContent = d && d.note ? d.note : "No benchmark run recorded yet";
        if(body) body.innerHTML = "";
        if(empty) empty.style.display = "block";
        var e1n = $("#benchE1Card"); if(e1n) e1n.style.display = "none";
        var cpun = $("#benchCpuCard"); if(cpun) cpun.style.display = "none";
        var defn = $("#benchDefinitiveCard"); if(defn) defn.style.display = "none";
        var kbn = $("#benchKeyBudgetCard"); if(kbn) kbn.style.display = "none";
        var gbn = $("#benchGlobalBudgetCard"); if(gbn) gbn.style.display = "none";
        return;
      }
      if(empty) empty.style.display = "none";
      var t = d.targets || {};
      var passes = d.passes || [];
      /* E1 limiter verdict (CHECKLIST 234): when the served file is
         the merged E1 file, show limiter-on vs limiter-off side by
         side with the verdict computed from the recorded runs. A
         polluted comparison (clean=false) shows the verdict text
         saying so — it is never presented as a clean verdict. */
      var e1Card = $("#benchE1Card");
      var comp = d.limiter_comparison;
      if(e1Card){
        if(comp){
          e1Card.style.display = "block";
          $("#benchE1Meta").textContent = comp.clean ? "Both modes clean — direct-mock canary ≥ 12,000 RPS in every pass" : "POLLUTED — at least one pass failed the direct-mock canary; no verdict drawn";
          var e1Body = $("#benchE1Body");
          e1Body.innerHTML = "";
          [["Limiter ON (default)", comp.on || []], ["Limiter OFF", comp.off || []]].forEach(function(pair){
            var ps = pair[1];
            var tr = document.createElement("tr");
            function cell(p, fn){ return p ? fn(p) : "—"; }
            var q1 = ps[0], q2 = ps[1];
            tr.innerHTML =
              '<td>' + pair[0] + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.errors.toLocaleString("en-US") + " / " + p.completed.toLocaleString("en-US"); }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.error_rate_pct.toFixed(1) + "%"; }) + '</td>' +
              '<td class="num">' + cell(q2, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }) + '</td>' +
              '<td class="num">' + cell(q2, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }) + '</td>';
            e1Body.appendChild(tr);
          });
          $("#benchE1Verdict").textContent = comp.verdict || "";
        } else {
          e1Card.style.display = "none";
        }
      }
      /* Hot-path CPU profile (CHECKLIST 250, reused by the ledger
         write-path pair in CHECKLIST 287-288): when the served file
         is the merged CPU file, show the before/after runs side by
         side with the verdict computed from the recorded runs. A
         polluted comparison (clean=false) shows the verdict text
         saying so — it is never presented as a clean verdict. The
         method line (which fix, which HEADs) is shown when the
         file carries one. */
      var cpuCard = $("#benchCpuCard");
      var cpu = d.cpu_profile;
      if(cpuCard){
        if(cpu){
          cpuCard.style.display = "block";
          $("#benchCpuMeta").textContent = (cpu.clean ? "Both runs clean — direct-mock canary ≥ 12,000 RPS in every pass" : "POLLUTED — at least one pass failed the direct-mock canary; no verdict drawn") + (cpu.method ? " · " + cpu.method : "");
          var cpuBody = $("#benchCpuBody");
          cpuBody.innerHTML = "";
          [["Before (no CPU fixes)", cpu.before || []], ["After (CPU fixes)", cpu.after || []]].forEach(function(pair){
            var ps = pair[1];
            var tr = document.createElement("tr");
            function cell(p, fn){ return p ? fn(p) : "—"; }
            var q1 = ps[0], q2 = ps[1];
            tr.innerHTML =
              '<td>' + pair[0] + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.errors.toLocaleString("en-US") + " / " + p.completed.toLocaleString("en-US"); }) + '</td>' +
              '<td class="num">' + cell(q1, function(p){ return p.error_rate_pct.toFixed(1) + "%"; }) + '</td>' +
              '<td class="num">' + cell(q2, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }) + '</td>' +
              '<td class="num">' + cell(q2, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }) + '</td>';
            cpuBody.appendChild(tr);
          });
          $("#benchCpuVerdict").textContent = cpu.verdict || "";
        } else {
          cpuCard.style.display = "none";
        }
      }
      /* Definitive re-measurement (CHECKLIST 273-274): when the
         served file is the merged definitive file, show the new
         measured run with its clean flag and verdict. A polluted
         run (clean=false) shows the verdict text saying so — it
         is never presented as the definitive measurement. */
      var defCard = $("#benchDefinitiveCard");
      var def = d.definitive_remeasurement;
      if(defCard){
        if(def){
          defCard.style.display = "block";
          $("#benchDefinitiveMeta").textContent = def.clean ? "Clean — direct-mock canary ≥ 12,000 RPS in every pass" : "POLLUTED — at least one pass failed the direct-mock canary; no verdict drawn";
          $("#benchDefinitiveVerdict").textContent = def.verdict || "";
        } else {
          defCard.style.display = "none";
        }
      }
      /* Key-budget hot-path fix (CHECKLIST 279-280): when the
         served file is the merged key-budget file, show the new
         measured run with its clean flag and verdict, including
         the before/after GetKeyBudget profile shares and the new
         top cost from the fresh profile. A polluted run
         (clean=false) shows the verdict text saying so — it is
         never presented as the measurement. */
      var kbCard = $("#benchKeyBudgetCard");
      var kb = d.keybudget_remeasurement;
      if(kbCard){
        if(kb){
          kbCard.style.display = "block";
          $("#benchKeyBudgetMeta").textContent = kb.clean ? "Clean — direct-mock canary ≥ 12,000 RPS in every pass" : "POLLUTED — at least one pass failed the direct-mock canary; no verdict drawn";
          $("#benchKeyBudgetVerdict").textContent = kb.verdict || "";
        } else {
          kbCard.style.display = "none";
        }
      }
      /* Global-budget hot-path fix (CHECKLIST 299-300): when the
         served file is the merged global-budget file, show the new
         measured run with its clean flag and verdict, including
         the before/after GetBudget profile shares and the new top
         cost from the fresh profile. A polluted run (clean=false)
         shows the verdict text saying so — it is never presented
         as the measurement. Honest scope: on today's hot paths
         the global-budget guard reads once per request, so the
         memo has no second read to save there — a within-noise
         move is reported as such in the verdict, never as a win. */
      var gbCard = $("#benchGlobalBudgetCard");
      var gb = d.globalbudget_remeasurement;
      if(gbCard){
        if(gb){
          gbCard.style.display = "block";
          $("#benchGlobalBudgetMeta").textContent = gb.clean ? "Clean — direct-mock canary ≥ 12,000 RPS in every pass" : "POLLUTED — at least one pass failed the direct-mock canary; no verdict drawn";
          $("#benchGlobalBudgetVerdict").textContent = gb.verdict || "";
        } else {
          gbCard.style.display = "none";
        }
      }
      var p1 = passes[0];
      if(p1){
        $("#benchLat").textContent = p1.added_latency_p50_ms.toFixed(3) + " ms";
        var latPill = $("#benchLatPill"); latPill.textContent = p1.added_latency_met ? "MET" : "MISSED"; latPill.className = "pill " + (p1.added_latency_met ? "up" : "down");
        $("#benchLatNote").textContent = "Target < " + t.added_latency_p50_ms + " ms · router p50 " + p1.router_p50_ms.toFixed(2) + " ms";
        $("#benchRps").textContent = Math.round(p1.rps_ok).toLocaleString("en-US");
        var rpsPill = $("#benchRpsPill"); rpsPill.textContent = p1.rps_met ? "MET" : "MISSED"; rpsPill.className = "pill " + (p1.rps_met ? "up" : "down");
        $("#benchRpsNote").textContent = "Target > " + t.rps_ok.toLocaleString("en-US") + " · " + p1.errors.toLocaleString("en-US") + " errors (" + p1.error_rate_pct.toFixed(1) + "%) · direct mock " + Math.round(p1.direct_rps).toLocaleString("en-US") + " RPS";
      }
      $("#benchMem").textContent = d.idle_mb.toFixed(1) + " MB";
      var memPill = $("#benchMemPill"); memPill.textContent = d.idle_met ? "MET" : "MISSED"; memPill.className = "pill " + (d.idle_met ? "up" : "down");
      $("#benchMemNote").textContent = "Target < " + t.idle_mb + " MB · ready " + Math.round(d.ready_v1_models_ms) + " ms (target < " + Math.round(t.ready_ms) + " ms) · " + (d.ready_met ? "ready MET" : "ready MISSED");
      var date = d.date ? new Date(d.date) : null;
      $("#benchMeta").textContent = "Run " + (date && !isNaN(date.getTime()) ? date.toLocaleString("en-GB", { day:"numeric", month:"short", year:"numeric", hour:"2-digit", minute:"2-digit" }) : (d.date || "unknown date")) + " · " + (d.rig_os || "") + " · " + (d.rig_cpus || "?") + " CPUs";
      body.innerHTML = "";
      passes.forEach(function(p){
        var tr = document.createElement("tr");
        var met = p.added_latency_met && p.rps_met;
        tr.innerHTML =
          '<td>Pass ' + p.pass + '</td>' +
          '<td class="num">' + p.added_latency_p50_ms.toFixed(3) + ' ms</td>' +
          '<td class="num">' + Math.round(p.rps_ok).toLocaleString("en-US") + '</td>' +
          '<td class="num">' + p.errors.toLocaleString("en-US") + ' / ' + p.completed.toLocaleString("en-US") + '</td>' +
          '<td class="num">' + p.error_rate_pct.toFixed(1) + '%</td>' +
          '<td class="num">' + p.peak_rss_mib.toFixed(1) + ' MiB</td>' +
          '<td>' + (met ? "MET" : "MISSED · latency " + benchVerdict(p.added_latency_met, "< " + t.added_latency_p50_ms + " ms") + " · RPS " + benchVerdict(p.rps_met, "> " + t.rps_ok.toLocaleString("en-US"))) + '</td>';
        body.appendChild(tr);
      });
      var rig = $("#benchRig");
      if(rig) rig.textContent = "Rig: " + (d.rig_os || "unknown") + " · " + (d.rig_cpus || "?") + " CPUs · " + (d.rig_cpu_model || "") + " · " + (d.rig_go_version || "") + (d.rig_note ? " — " + d.rig_note : "");
    }).catch(function(){
      $("#benchMeta").textContent = "Benchmark feed unavailable — check the router is running and reload this page.";
    });
  }
  /* ---------- Benchmark history: every recorded run (GET /dashboard/benchmark/history, CHECKLIST 309-310) ----------
     One row per recorded benchmark-*.json file, newest first, with
     its kind, clean flag, pass-1/pass-2 latency + RPS, and its
     verdict (the recorded verdict text for merged files, the
     server-computed target verdicts for plain runs). The chart is
     SVG only, built the same way as the provider history charts:
     pass-1 added latency over the runs in date order, clean runs
     solid, polluted runs hollow, with the 0.5 ms target as a dashed
     line. Nothing here is invented — every value comes from the
     recorded files; a file the feed could not read appears in the
     note as skipped, never as a row. */
  function benchHistoryDate(d){
    if(!d) return "unknown date";
    var dt = new Date(d);
    if(isNaN(dt.getTime())) return d;
    return dt.toLocaleString("en-GB", { day:"numeric", month:"short", year:"numeric", hour:"2-digit", minute:"2-digit" });
  }
  function benchHistoryChartSVG(runs){
    var W = 640, H = 170, padL = 52, padR = 12, padT = 14, padB = 24;
    var vals = [];
    runs.forEach(function(run){
      var p = (run.passes || [])[0];
      if(p) vals.push({ v: p.added_latency_p50_ms, clean: !!run.clean, date: run.date });
    });
    if(!vals.length) return "";
    var max = 0.5;
    vals.forEach(function(p){ if(p.v > max) max = p.v; });
    max = max * 1.1;
    function x(i){ return padL + (vals.length <= 1 ? (W - padL - padR) / 2 : i * (W - padL - padR) / (vals.length - 1)); }
    function y(v){ return padT + (1 - v / max) * (H - padT - padB); }
    function shortDate(d){ var dt = new Date(d); if(!d || isNaN(dt.getTime())) return ""; return dt.toLocaleString("en-GB", { day:"numeric", month:"short" }); }
    var out = "";
    var ty = y(0.5);
    out += '<line x1="' + padL + '" y1="' + ty.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + ty.toFixed(1) + '" stroke="var(--text-3)" stroke-width="1" stroke-dasharray="3 4"/>';
    out += '<text x="' + (W - padR) + '" y="' + (ty - 4).toFixed(1) + '" text-anchor="end" font-size="10" fill="var(--text-3)">target 0.5 ms</text>';
    out += '<text x="' + (padL - 6) + '" y="' + (y(max) + 3).toFixed(1) + '" text-anchor="end" font-size="10" fill="var(--text-3)">' + max.toFixed(1) + ' ms</text>';
    out += '<text x="' + (padL - 6) + '" y="' + (y(0) + 3).toFixed(1) + '" text-anchor="end" font-size="10" fill="var(--text-3)">0</text>';
    var coords = vals.map(function(p, i){ return [x(i), y(p.v)]; });
    out += '<polyline fill="none" stroke="var(--green-dot)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" points="' + coords.map(function(q){ return q[0].toFixed(1) + "," + q[1].toFixed(1); }).join(" ") + '"/>';
    vals.forEach(function(p, i){
      var q = coords[i];
      if(p.clean){
        out += '<circle cx="' + q[0].toFixed(1) + '" cy="' + q[1].toFixed(1) + '" r="3" fill="var(--green-dot)"/>';
      } else {
        out += '<circle cx="' + q[0].toFixed(1) + '" cy="' + q[1].toFixed(1) + '" r="3.5" fill="var(--bg)" stroke="var(--red-dot)" stroke-width="1.5"/>';
      }
    });
    var labelIdx = [0];
    if(vals.length > 2) labelIdx.push(Math.floor(vals.length / 2));
    if(vals.length > 1) labelIdx.push(vals.length - 1);
    labelIdx.forEach(function(i, k){
      var anchor = k === 0 ? "start" : (k === labelIdx.length - 1 ? "end" : "middle");
      out += '<text x="' + coords[i][0].toFixed(1) + '" y="' + (H - 6) + '" text-anchor="' + anchor + '" font-size="10" fill="var(--text-3)">' + shortDate(vals[i].date) + '</text>';
    });
    return '<svg viewBox="0 0 ' + W + ' ' + H + '" width="100%" height="170" role="img" aria-label="Added latency pass 1 over recorded runs">' + out + '</svg>';
  }
  function loadBenchmarkHistory(){
    if(!window.fetch) return;
    fetch("/dashboard/benchmark/history").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var card = $("#benchHistoryCard");
      var body = $("#benchHistoryBody");
      var empty = $("#benchHistoryEmpty");
      var note = $("#benchHistoryNote");
      var meta = $("#benchHistoryMeta");
      var chartWrap = $("#benchHistoryChartWrap");
      var chart = $("#benchHistoryChart");
      if(!d || !d.recorded || !d.runs || d.runs.length === 0){
        if(card) card.style.display = "block";
        if(meta) meta.textContent = d && d.note ? d.note : "No benchmark history recorded yet";
        if(body) body.innerHTML = "";
        if(empty) empty.style.display = "block";
        if(chartWrap) chartWrap.style.display = "none";
        if(note) note.textContent = "";
        return;
      }
      if(card) card.style.display = "block";
      if(empty) empty.style.display = "none";
      if(chartWrap) chartWrap.style.display = "block";
      var runs = d.runs.slice();
      if(meta) meta.textContent = runs.length + " recorded run" + (runs.length === 1 ? "" : "s") + " · newest first below · chart oldest first";
      if(chart) chart.innerHTML = benchHistoryChartSVG(runs);
      if(note){
        var skipped = d.skipped || [];
        note.textContent = skipped.length ? ("Skipped " + skipped.length + " file" + (skipped.length === 1 ? "" : "s") + " the feed could not read: " + skipped.map(function(s){ return s.file + " (" + s.reason + ")"; }).join("; ")) : "Every recorded file parsed — no run skipped. Merged files (definitive / CPU / key-budget / ledger / limiter) re-present the run the merge script recorded; their component runs are the same files listed separately when they were recorded on their own.";
      }
      if(body){
        body.innerHTML = "";
        runs.slice().reverse().forEach(function(run){
          var tr = document.createElement("tr");
          var p1 = (run.passes || [])[0], p2 = (run.passes || [])[1];
          var tdFile = document.createElement("td");
          var fileName = document.createElement("span"); fileName.className = "mono"; fileName.textContent = run.file || "unknown file";
          var fileDate = document.createElement("div"); fileDate.className = "sub"; fileDate.textContent = benchHistoryDate(run.date);
          tdFile.appendChild(fileName); tdFile.appendChild(fileDate);
          tr.appendChild(tdFile);
          var tdKind = document.createElement("td"); tdKind.textContent = run.kind || "run"; tr.appendChild(tdKind);
          var tdClean = document.createElement("td");
          var pill = document.createElement("span"); pill.className = "pill " + (run.clean ? "up" : "down"); pill.textContent = run.clean ? "CLEAN" : "POLLUTED";
          tdClean.appendChild(pill); tr.appendChild(tdClean);
          function numCell(p, fn){
            var td = document.createElement("td"); td.className = "num";
            td.textContent = p ? fn(p) : "—";
            return td;
          }
          tr.appendChild(numCell(p1, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }));
          tr.appendChild(numCell(p1, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }));
          tr.appendChild(numCell(p2, function(p){ return p.added_latency_p50_ms.toFixed(3) + " ms"; }));
          tr.appendChild(numCell(p2, function(p){ return Math.round(p.rps_ok).toLocaleString("en-US"); }));
          var tdVerdict = document.createElement("td");
          tdVerdict.style.cssText = "font-size:12.5px; color:var(--text-2); max-width:340px";
          tdVerdict.textContent = (run.verdict || "") + (run.fix ? " — " + run.fix : "");
          tr.appendChild(tdVerdict);
          body.appendChild(tr);
        });
      }
    }).catch(function(){
      var meta = $("#benchHistoryMeta");
      if(meta) meta.textContent = "Benchmark history feed unavailable — check the router and reload.";
    });
  }
  /* ---------- Release verification: last recorded `release verify` run (GET /dashboard/release-verify, CHECKLIST 289-290) ----------
     Every value comes from the committed record (the 267-268
     snapshot proof, re-run by 289-290) — the feed serves that
     record only. The recorded run is an UNSIGNED snapshot, so its
     verdict is FAILED, correctly: the bundle/signature checks fail
     by design and the checks that can pass on an unsigned snapshot
     all pass. A failed verdict is rendered as a failure with the
     recorded reason, never rewritten as a pass; a real signed
     release must print VERIFIED. Items 307-308 add the record's
     `gate` field, rendered in the note line: the in-job verify is
     a POST-PUBLISH TRIPWIRE by final design — a true pre-publish
     gate needs GoReleaser Pro (`--prepare`/`publish`), which the
     pinned OSS v2.20.2 does not have — never presented as a
     pre-publish gate. */
  function loadReleaseVerify(){
    if(!window.fetch) return;
    fetch("/dashboard/release-verify").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var body = $("#benchReleaseBody");
      var empty = $("#benchReleaseEmpty");
      if(!d || !d.recorded){
        $("#benchReleaseMeta").textContent = d && d.note ? d.note : "No release-verify run recorded yet";
        if(body) body.innerHTML = "";
        if(empty) empty.style.display = "block";
        $("#benchReleaseNote").textContent = "";
        return;
      }
      if(empty) empty.style.display = "none";
      var c = d.checks || {};
      var t = d.totals || {};
      $("#benchReleaseMeta").textContent = "Tag " + (d.tag || "unknown") + " · " + (d.date || "unknown date") + " · exit " + (d.exit_code === undefined ? "?" : d.exit_code);
      if(body){
        body.innerHTML = "";
        var rows = [
          ["Checksums (SHA-256)", (c.checksums ? c.checksums.matched + " / " + c.checksums.checked + " match" : "—"), (c.checksums && c.checksums.note) || ""],
          ["Archives", (c.archives ? c.archives.ok + " / " + c.archives.expected + " ok (Windows " + c.archives.windows_ok + " / 2)" : "—"), (c.archives && c.archives.note) || ""],
          ["SBOM (SPDX-JSON)", (c.sbom ? c.sbom.ok + " / " + c.sbom.expected + " ok" : "—"), (c.sbom && c.sbom.note) || ""],
          ["Sigstore bundles", (c.bundles ? c.bundles.ok + " / " + c.bundles.expected + " ok · " + c.bundles.failed + " failed" : "—"), (c.bundles && c.bundles.note) || ""],
          ["Signatures (cosign)", (c.signatures ? c.signatures.ok + " / " + c.signatures.expected + " ok · " + c.signatures.failed + " failed" : "—"), (c.signatures && c.signatures.note) || ""],
          ["Attestations", (c.attestations ? c.attestations.skipped + " / " + c.attestations.expected + " skipped" : "—"), (c.attestations && c.attestations.note) || ""]
        ];
        rows.forEach(function(row){
          var tr = document.createElement("tr");
          tr.innerHTML = '<td>' + row[0] + '</td><td class="num">' + row[1] + '</td><td>' + row[2] + '</td>';
          body.appendChild(tr);
        });
        var tr = document.createElement("tr");
        tr.innerHTML = '<td>Verdict</td><td class="num">' + (d.verdict || "—") + ' · ' + (t.ok || 0) + ' ok / ' + (t.failed || 0) + ' failed / ' + (t.skipped || 0) + ' skipped</td><td>' + (d.verdict_note || "") + '</td>';
        body.appendChild(tr);
      }
      $("#benchReleaseNote").textContent = (d.gate || "") + " " + (d.windows_execution || "") + " " + (d.ci_wiring || "");
    }).catch(function(){
      $("#benchReleaseMeta").textContent = "Release-verify feed unavailable — check the router and reload.";
    });
  }
  $("#benchRefreshBtn").addEventListener("click", loadBenchmark);
  $("#benchRefreshBtn").addEventListener("click", loadReleaseVerify);
  $("#benchRefreshBtn").addEventListener("click", loadMemstats);

  /* ---------- Live memory: this process (GET /dashboard/memstats) ----------
     Every number is read live from the running router at fetch time —
     heap from runtime.MemStats, RSS from /proc, goroutines, in-flight
     requests, GC counters. Nothing here comes from a recorded run. */
  function loadMemstats(){
    if(!window.fetch) return;
    fetch("/dashboard/memstats").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      $("#memHeap").textContent = d.heap_alloc_mib.toFixed(1) + " MiB";
      $("#memHeapNote").textContent = "HeapSys " + d.heap_sys_mib.toFixed(1) + " MiB · " + d.heap_objects.toLocaleString("en-US") + " objects · HeapInuse " + d.heap_inuse_mib.toFixed(1) + " MiB";
      $("#memRss").textContent = d.rss_available ? d.rss_mib.toFixed(1) + " MiB" : "n/a";
      $("#memRssNote").textContent = "Memory limit " + (d.memory_limit_mib ? d.memory_limit_mib.toFixed(0) + " MiB" : "none") + " · GOGC " + d.gogc;
      $("#memGo").textContent = d.goroutines + " · " + (d.in_flight_available ? d.in_flight : "n/a");
      $("#memGoNote").textContent = "GC: " + d.num_gc + " collections · " + d.gc_pause_total_ms.toFixed(0) + " ms total pause · " + (d.gc_cpu_fraction * 100).toFixed(1) + "% GC CPU";
      $("#memLiveMeta").textContent = "Uptime " + Math.round(d.uptime_seconds) + " s · " + d.requests_total.toLocaleString("en-US") + " requests · " + d.go_version;
    }).catch(function(){
      $("#memLiveMeta").textContent = "Memory feed unavailable — check the router is running and reload this page.";
      $("#memHeapNote").textContent = "Memory feed unavailable";
      $("#memRssNote").textContent = "Memory feed unavailable";
      $("#memGoNote").textContent = "Memory feed unavailable";
    });
  }

  /* ---------- Streaming delivery: last measured SSE run (GET /dashboard/streaming) ----------
     Every number comes from the streaming-results file recorded by
     scripts/bench-sse.sh — median/p99 token-delivery latency
     before (batching off) and after (batching on) at each mock
     cadence. There is NO latency target for token delivery, so
     nothing here is scored MET/MISSED: the numbers are the
     measurement. Batching (in the chat-completions stream handler
     handleChatStream and the Responses stream handler
     handleResponsesStream only — no other stream handler uses this
     batcher) is a throughput trade, not a latency
     win — at a 10 ms upstream cadence each token waits the full
     8 ms timer, so the "on" median is honestly worse; the win is
     ~3x fewer Flush calls under fast streams. No run yet means
     the honest empty state, never invented numbers. */
  function loadStreaming(){
    if(!window.fetch) return;
    fetch("/dashboard/streaming").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var empty = $("#sseEmpty");
      var body = $("#sseBody");
      var note = $("#sseNote");
      if(!d || !d.recorded){
        $("#sseMeta").textContent = d && d.note ? d.note : "No streaming run recorded yet";
        if(body) body.innerHTML = "";
        if(empty) empty.style.display = "block";
        if(note) note.textContent = "";
        return;
      }
      if(empty) empty.style.display = "none";
      var date = d.date ? new Date(d.date) : null;
      $("#sseMeta").textContent = "Run " + (date && !isNaN(date.getTime()) ? date.toLocaleString("en-GB", { day:"numeric", month:"short", year:"numeric", hour:"2-digit", minute:"2-digit" }) : (d.date || "unknown date")) + " · " + (d.rig_os || "") + " · " + (d.rig_cpus || "?") + " CPUs";
      body.innerHTML = "";
      (d.scenarios || []).forEach(function(sc){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td>' + sc.cadence_ms + ' ms</td>' +
          '<td class="num">' + sc.tokens + '</td>' +
          '<td class="num">' + sc.before.median_ms.toFixed(2) + ' ms</td>' +
          '<td class="num">' + sc.after.median_ms.toFixed(2) + ' ms</td>' +
          '<td class="num">' + sc.before.p99_ms.toFixed(2) + ' ms</td>' +
          '<td class="num">' + sc.after.p99_ms.toFixed(2) + ' ms</td>';
        body.appendChild(tr);
      });
      if(note){
        var b = d.batching || {};
        var nd = d.tcp_nodelay || {};
        note.textContent = "Hybrid batching (chat-completions stream handleChatStream + Responses stream handleResponsesStream only): one Flush per " + (b.max_tokens || 3) + " tokens or " + (b.max_delay_ms || 8) + " ms, whichever comes first; [DONE] and error events always flush immediately. " +
          "TCP_NODELAY " + (nd.verified ? "verified set" : "not verified") + " on inbound + provider connections. " +
          "No latency target exists for token delivery — these are measured values, not a pass/fail verdict. " +
          (d.note || "");
      }
    }).catch(function(){
      $("#sseMeta").textContent = "Streaming feed unavailable — check the router is running and reload this page.";
    });
  }
  $("#benchRefreshBtn").addEventListener("click", loadStreaming);

  /* ---------- Router keys: live config keys only (GET /dashboard/keys) ---------- */
  /* Every row comes from GET /dashboard/keys — the gateway keys in
     the loaded config (name, scopes, budget, created, expiry,
     fingerprint, traffic limits). The value shown is a fixed mask:
     the raw key is shown exactly once when issued and only its
     SHA-256 hash is stored, so the dashboard cannot display or
     recover it. Last-used is not tracked by the router, so the row
     says so instead of inventing a time. Expiry, traffic limits,
     regeneration, single-key disable/re-enable and single-key
     revoke ARE wired: the manage form below POSTs to
     /admin/keys/{id} (expiry + limits) and /admin/keys/{id}/rotate
     (regenerate — the new key is shown once, the old one dies at
     once), and each row's Disable/Enable button POSTs
     /admin/keys/{id} {"disabled":true/false} while its Revoke
     button DELETEs /admin/keys/{id} with the typed confirmation
     "DELETE <id>". The operator's gateway key is typed fresh per action,
     sent once with that request, and cleared afterwards — never
     stored in the browser. Issuing a brand-new key from the
     dashboard IS wired (B3-06): the "+ New router key" button
     POSTs to /admin/keys (handleKeyCreate, Tier 2) with a prompted
     name — scopes default to ["chat", "models"] — and shows the
     raw key once in the box below the manage form, like rotate
     does; the keys list reloads after. Daily/weekly/monthly
     per-key $ caps ARE wired: the
     manage form's Daily/Weekly/Monthly inputs save through POST
     /api/usage/budget (adminHeaders() auth — the sidebar
     operator key, cleared after the call) and the values are
     re-read from the live GET /dashboard/key-budgets feed after
     every save, so the form always shows the stored caps, never
     the typed ones. Devices on a key ARE wired (B3-02): the card
     below the router keys calls GET /v1/me/status with the sidebar
     operator key (adminHeaders, read once, never stored) and
     renders that key's devices — fingerprint, first/last seen,
     request count — newest first, from the server's device
     tracker (SHA-256 of peer IP + User-Agent; raw IP/UA never
     stored). The devices card reports only the typed key's own
     devices; the keys feed now also carries device_count per key
     (fe49e02), so every key card shows its own
     "{count} device(s)" in the meta line below. */
  var routerKeys = [];
  function fmtKeyDate(iso){
    var d = new Date(iso);
    if(isNaN(d.getTime())) return "unknown";
    return d.toLocaleDateString("en-GB", { day:"numeric", month:"short", year:"numeric" });
  }
  function renderRouterKeys(){
    var host = $("#routerKeys"); host.innerHTML = "";
    var count = $("#routerKeyCount");
    if(count) count.textContent = routerKeys.length + (routerKeys.length === 1 ? " key" : " keys");
    var empty = $("#routerKeysEmpty");
    if(empty) empty.style.display = routerKeys.length ? "none" : "block";
    /* Quick start shows the first key's mask (or "No key yet"). */
    var qk = $("#routerKeyVal");
    if(qk) qk.textContent = routerKeys.length ? routerKeys[0].masked : "No key yet";
    routerKeys.forEach(function(k){
      var row = document.createElement("div"); row.className = "key-row";
      var scopes = (k.scopes && k.scopes.length) ? k.scopes.join(", ") : "no scopes listed";
      var budget = k.budget_usd > 0 ? " · Budget " + fmtMoney2(k.budget_usd) : " · No per-key budget";
      var status = k.disabled ? '<span class="pill down">disabled</span>' : (k.expired ? '<span class="pill down">expired</span>' : '<span class="pill up">active</span>');
      var expiry = k.expires_at ? " · Expires " + fmtKeyDate(k.expires_at) : " · Never expires";
      var limits = (k.requests_per_minute > 0 || k.tokens_per_minute > 0)
        ? " · Limits " + (k.requests_per_minute > 0 ? fmtNum(k.requests_per_minute) + " req/min" : "req unlimited") + " · " + (k.tokens_per_minute > 0 ? fmtTokens(k.tokens_per_minute) + " tok/min" : "tok unlimited")
        : " · No traffic limits";
      var fp = k.fingerprint ? " · " + escHtml(k.fingerprint) : "";
      /* Per-key guardrails (CHECKLIST 245): the registered names
         that must guard this key's requests; empty means the
         global blocking config guards it. */
      var gr = (k.guardrails && k.guardrails.length) ? " · Guardrails " + escHtml(k.guardrails.join(", ")) : "";
      /* Per-key device count (B3-02): the keys feed carries
         device_count per key (fe49e02); 0 when no device seen yet. */
      var dc = (typeof k.device_count === "number" && k.device_count >= 0) ? k.device_count : 0;
      var devices = " · " + dc + (dc === 1 ? " device" : " devices");
      row.innerHTML = '<span class="dot ' + ((k.expired || k.disabled) ? "red" : "green") + '"></span>' +
        '<div><div class="key-name">' + escHtml(k.name || k.id) + ' ' + status + '</div>' +
        '<div class="key-meta">Created ' + fmtKeyDate(k.created_at) + ' · Last used: not tracked · ' + escHtml(scopes) + budget + expiry + limits + fp + gr + devices + '</div></div>' +
        '<span class="key-val" style="margin-left:auto">' + escHtml(k.masked || "crk_••••••••") + '</span>' +
        '<button class="btn small" data-toggle-disabled data-key-id="' + escHtml(k.id) + '">' + (k.disabled ? "Enable" : "Disable") + '</button>' +
        '<button class="btn small danger" data-revoke data-key-id="' + escHtml(k.id) + '">Revoke</button>';
      host.appendChild(row);
    });
    syncKeyManageForm();
  }
  function loadRouterKeys(){
    fetch("/dashboard/keys").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      routerKeys = Array.isArray(d.keys) ? d.keys : [];
      renderRouterKeys();
      /* The D/W/M $ caps prefill from the key-budgets feed, so
         refresh it whenever the Keys view loads — otherwise the
         manage form shows blanks until the Costs section was
         opened once. */
      refreshKeyDwmFromFeed();
    }).catch(function(){ /* keep the honest empty state */ });
  }
  loadRouterKeys();
  /* ---------- Devices on a key (GET /v1/me/status, B3-02) ----------
     The per-key device tracker lives in the server
     (internal/server/keydevices.go): one fingerprint per distinct
     (peer IP, User-Agent), with first/last seen and a request
     count, recorded on admitted /v1 requests. The dashboard can
     only ask for the typed key's own devices — /v1/me/status
     answers for the caller key — so this loads through the
     sidebar operator key (adminHeaders: read once, cleared
     either way, never stored), exactly like the admin-scoped
     Costs feed. Until it loads, the card shows its honest note;
     after a load with no devices it says so; a refused key
     says the key was refused, never a faked count. */
  function loadKeyDevices(){
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/v1/me/status", { headers: headers }).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var devices = (d && Array.isArray(d.devices)) ? d.devices : [];
      var label = (d && d.name) ? d.name : ((d && d.key_id) ? d.key_id : "this key");
      var sum = $("#keyDevicesSummary");
      if(sum){ sum.style.display = "block"; sum.textContent = fmtNum(devices.length) + (devices.length === 1 ? " device" : " devices") + " under key " + label + ((d && d.fingerprint) ? " (" + d.fingerprint + ")" : ""); }
      var note = $("#keyDevicesNote");
      if(note) note.style.display = "none";
      var body = $("#keyDevicesBody");
      if(body){
        body.innerHTML = "";
        devices.forEach(function(dev){
          var tr = document.createElement("tr");
          tr.innerHTML = '<td class="mono">' + escHtml(dev.fingerprint || "—") + '</td><td>' + fmtClock(dev.first_seen_at) + '</td><td>' + fmtClock(dev.last_seen_at) + '</td><td class="num">' + fmtNum(dev.requests || 0) + '</td>';
          body.appendChild(tr);
        });
      }
      var wrap = $("#keyDevicesTableWrap");
      if(wrap) wrap.style.display = devices.length ? "block" : "none";
      var empty = $("#keyDevicesEmpty");
      if(empty) empty.style.display = devices.length ? "none" : "block";
    }).catch(function(e){
      var note = $("#keyDevicesNote");
      if(note){
        note.style.display = "block";
        note.textContent = (e && String(e.message || e).indexOf("401") !== -1)
          ? "That key was refused — check the gateway key and try again."
          : "Devices unavailable — the status feed did not answer (it needs a gateway key).";
      }
    });
  }
  var keyDevicesLoadBtn = $("#keyDevicesLoadBtn");
  if(keyDevicesLoadBtn) keyDevicesLoadBtn.addEventListener("click", loadKeyDevices);
  /* Re-read the D/W/M $ caps from the live GET
     /dashboard/key-budgets feed (unauthenticated — its rows carry
     daily/weekly/monthly limit_usd) and prefill the manage form
     from it, so the form shows the stored caps after a save and
     whenever the Keys view opens. */
  function refreshKeyDwmFromFeed(){
    fetch("/dashboard/key-budgets").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      applyKeyBudgets(d);
      prefillKeyManageForm();
    }).catch(function(){ /* keep the current fields; the feed is best-effort here */ });
  }
  /* ---------- Key manage form: expiry + traffic limits + regeneration ----------
     Live from GET /dashboard/keys, saved via POST /admin/keys/{id} and
     POST /admin/keys/{id}/rotate (both Tier 2 — the operator's gateway
     key is typed fresh per action, sent once as Authorization: Bearer,
     and cleared from the field either way, never stored). The select
     pre-fills from the chosen key's live record; an empty limit field
     means "leave unchanged" on save (0 is never sent — clearing a
     limit is done by typing 0, which the server accepts as unlimited).
     An empty expiry field means "leave unchanged"; ticking "Clear
     expiry" removes it. A rotated key is shown once in the box below
     the form and never again.
     Daily/weekly/monthly $ caps live in the same form but save
     separately (saveKeyDwmLimits, "Save $ caps"): POST
     /api/usage/budget with {apiKeyId, dailyLimitUsd,
     weeklyLimitUsd, monthlyLimitUsd} through adminHeaders() —
     the sidebar operator key, cleared after the call like every
     other admin POST. Empty means "leave unchanged" (a cap can
     only be cleared by deleting the whole budget — POST
     /dashboard/key-budgets with delete=true, in the Costs
     section); 0 or a negative value is refused by the server
     with a 400 naming the window, shown verbatim in the toast.
     After a successful save the caps are re-read from the live
     GET /dashboard/key-budgets feed (whose rows carry
     daily/weekly/monthly limit_usd) and the form is prefilled
     from that feed, so it never shows a value the server did
     not store. A key with no budget row yet cannot take D/W/M
     caps through this POST — the server 400s naming limitUsd,
     shown verbatim; set its rolling 5 h budget first (Costs →
     Per-key rolling budgets), which creates the row. */
  function toLocalInput(iso){
    if(!iso) return "";
    var d = new Date(iso);
    if(isNaN(d.getTime())) return "";
    function p(n){ return (n < 10 ? "0" : "") + n; }
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + "T" + p(d.getHours()) + ":" + p(d.getMinutes());
  }
  function syncKeyManageForm(){
    var sel = $("#keyManageSelect");
    if(!sel) return;
    var current = sel.value;
    sel.innerHTML = "";
    routerKeys.forEach(function(k){
      var o = document.createElement("option");
      o.value = k.id;
      o.textContent = (k.name ? k.name + " — " : "") + k.id;
      sel.appendChild(o);
    });
    if(current && routerKeys.some(function(k){ return k.id === current; })) sel.value = current;
    prefillKeyManageForm();
  }
  function prefillKeyManageForm(){
    var sel = $("#keyManageSelect"); if(!sel || !sel.value) return;
    var k = null;
    routerKeys.forEach(function(rk){ if(rk.id === sel.value) k = rk; });
    var exp = $("#keyManageExpiry"); if(exp) exp.value = k && k.expires_at ? toLocalInput(k.expires_at) : "";
    var rpm = $("#keyManageRPM"); if(rpm) rpm.value = k && k.requests_per_minute > 0 ? k.requests_per_minute : "";
    var tpm = $("#keyManageTPM"); if(tpm) tpm.value = k && k.tokens_per_minute > 0 ? k.tokens_per_minute : "";
    var gr = $("#keyManageGuardrails"); if(gr) gr.value = k && k.guardrails && k.guardrails.length ? k.guardrails.join(", ") : "";
    var clr = $("#keyManageClearExpiry"); if(clr) clr.checked = false;
    /* Daily/weekly/monthly $ caps (M10-7 follow-up): prefilled
       from the live GET /dashboard/key-budgets feed — each row
       carries daily/weekly/monthly limit_usd (nil = no cap set).
       Once the feed has loaded, a selected key with no row gets
       its fields cleared — leaving the previous key's caps
       displayed would lie about what is stored. While the feed
       is still pending the fields are left alone: the feed
       simply has not arrived, and wiping a typed value would
       lie about what is stored. */
    var dwmRow = null;
    keyBudgetRows.forEach(function(b){ if(b.key_id === sel.value) dwmRow = b; });
    var dEl = $("#keyManageDaily"); if(dEl && dwmRow) dEl.value = dwmRow.daily && dwmRow.daily.limit_usd != null ? dwmRow.daily.limit_usd : "";
    var wEl = $("#keyManageWeekly"); if(wEl && dwmRow) wEl.value = dwmRow.weekly && dwmRow.weekly.limit_usd != null ? dwmRow.weekly.limit_usd : "";
    var mEl = $("#keyManageMonthly"); if(mEl && dwmRow) mEl.value = dwmRow.monthly && dwmRow.monthly.limit_usd != null ? dwmRow.monthly.limit_usd : "";
    if(keyBudgetsLoaded && !dwmRow){ if(dEl) dEl.value = ""; if(wEl) wEl.value = ""; if(mEl) mEl.value = ""; }
  }
  function keyManageError(res){
    var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
    if(res.status === 401) msg += " — use a valid gateway key (an expired key answers 401 naming its expiry).";
    return msg;
  }
  function keyManageGwKey(){
    var el = $("#keyManageGwKey");
    var v = el ? el.value.trim() : "";
    if(el) el.value = ""; /* never retain the typed key */
    return v;
  }
  var keyManageSel = $("#keyManageSelect");
  if(keyManageSel) keyManageSel.addEventListener("change", prefillKeyManageForm);
  var keyManageSaveBtn = $("#keyManageSaveBtn");
  if(keyManageSaveBtn) keyManageSaveBtn.addEventListener("click", function(){
    var sel = $("#keyManageSelect");
    var keyId = sel ? sel.value : "";
    if(!keyId){ toast("Pick a key first"); return; }
    var gwKey = keyManageGwKey();
    if(!gwKey){ toast("Type your gateway key — it authorises this change and is never stored"); return; }
    var update = {};
    var clr = $("#keyManageClearExpiry");
    if(clr && clr.checked){
      update.clear_expiry = true;
    } else {
      var expEl = $("#keyManageExpiry");
      if(expEl && expEl.value){
        var d = new Date(expEl.value);
        if(isNaN(d.getTime())){ toast("Expiry is not a valid date"); return; }
        update.expires_at = d.toISOString();
      }
    }
    var rpmEl = $("#keyManageRPM");
    if(rpmEl && rpmEl.value !== ""){
      var rpm = parseInt(rpmEl.value, 10);
      if(isNaN(rpm) || rpm < 0){ toast("Requests / min must be 0 or more (0 = unlimited)"); return; }
      update.requests_per_minute = rpm;
    }
    var tpmEl = $("#keyManageTPM");
    if(tpmEl && tpmEl.value !== ""){
      var tpm = parseInt(tpmEl.value, 10);
      if(isNaN(tpm) || tpm < 0){ toast("Tokens / min must be 0 or more (0 = unlimited)"); return; }
      update.tokens_per_minute = tpm;
    }
    /* Per-key guardrails (CHECKLIST 245): comma-separated names.
       Empty leaves the key's list unchanged; an unknown name is
       refused by the server with a 400 naming it. */
    var grEl = $("#keyManageGuardrails");
    if(grEl && grEl.value.trim() !== ""){
      var names = grEl.value.split(",").map(function(s){ return s.trim(); }).filter(function(s){ return s !== ""; });
      if(names.length) update.guardrails = names;
    }
    fetch("/admin/keys/" + encodeURIComponent(keyId), {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify(update)
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(keyManageError(res)); return; }
      toast("Key updated" + (res.body && res.body.note ? " — " + res.body.note : ""));
      loadRouterKeys();
    }).catch(function(err){
      toast("Could not save the key update: " + err.message);
    });
  });
  /* ---------- Daily/weekly/monthly $ caps (M10-7 follow-up) ----------
     Saved separately from expiry/traffic limits: POST
     /api/usage/budget with {apiKeyId, dailyLimitUsd,
     weeklyLimitUsd, monthlyLimitUsd} through adminHeaders() —
     the sidebar operator key, cleared after the call. Empty
     means "leave unchanged" and is never sent; a typed 0 or
     negative value is refused here with a plain toast, and any
     server refusal (a 400 naming the window, or the fresh-key
     "limitUsd is required" 400) is shown verbatim. On success
     the caps are re-read from the live key-budgets feed, never
     trusted from the typed inputs. */
  function dwmError(res){
    var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
    return msg;
  }
  function saveKeyDwmLimits(){
    var sel = $("#keyManageSelect");
    var keyId = sel ? sel.value : "";
    if(!keyId){ toast("Pick a key first"); return; }
    var update = {apiKeyId: keyId};
    var any = false;
    var fields = [["keyManageDaily", "dailyLimitUsd", "Daily"], ["keyManageWeekly", "weeklyLimitUsd", "Weekly"], ["keyManageMonthly", "monthlyLimitUsd", "Monthly"]];
    for(var i = 0; i < fields.length; i++){
      var el = $("#" + fields[i][0]);
      if(el && el.value !== ""){
        var v = parseFloat(el.value);
        if(isNaN(v)){ toast(fields[i][2] + " $ cap is not a number"); return; }
        if(v <= 0){ toast(fields[i][2] + " $ cap must be more than $0 — the server refuses 0 and negative caps"); return; }
        update[fields[i][1]] = v;
        any = true;
      }
    }
    if(!any){ toast("Type a daily, weekly or monthly $ cap first — empty leaves the stored caps unchanged"); return; }
    var headers = adminHeaders();
    if(!headers) return; /* adminHeaders already toasted */
    var btn = $("#keyManageDwmSaveBtn");
    if(btn) btn.disabled = true;
    fetch("/api/usage/budget", {
      method: "POST",
      headers: headers,
      body: JSON.stringify(update)
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(dwmError(res)); return; }
      toast("Daily/weekly/monthly $ caps saved");
      refreshKeyDwmFromFeed();
    }).catch(function(err){
      toast("Could not save the $ caps: " + err.message);
    }).then(function(){ if(btn){ btn.disabled = false; } });
  }
  var keyManageDwmSaveBtn = $("#keyManageDwmSaveBtn");
  if(keyManageDwmSaveBtn) keyManageDwmSaveBtn.addEventListener("click", saveKeyDwmLimits);
  var keyManageRotateBtn = $("#keyManageRotateBtn");
  if(keyManageRotateBtn) keyManageRotateBtn.addEventListener("click", function(){
    var sel = $("#keyManageSelect");
    var keyId = sel ? sel.value : "";
    if(!keyId){ toast("Pick a key first"); return; }
    if(!window.confirm("Regenerate this key? The old key stops working immediately — every app using it must switch to the new key, shown once below.")) return;
    var gwKey = keyManageGwKey();
    if(!gwKey){ toast("Type your gateway key — it authorises this change and is never stored"); return; }
    fetch("/admin/keys/" + encodeURIComponent(keyId) + "/rotate", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify({})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(keyManageError(res)); return; }
      var box = $("#rotatedKeyBox");
      var val = $("#rotatedKeyVal");
      if(box && val && res.body && res.body.gateway_key){
        val.textContent = res.body.gateway_key;
        box.style.display = "block";
      }
      toast("Key regenerated — the old key no longer works; save the new key now");
      loadRouterKeys();
    }).catch(function(err){
      toast("Could not regenerate the key: " + err.message);
    });
  });
  var rotatedKeyCopyBtn = $("#rotatedKeyCopyBtn");
  if(rotatedKeyCopyBtn) rotatedKeyCopyBtn.addEventListener("click", function(){
    var val = $("#rotatedKeyVal");
    if(!val || !val.textContent) return;
    if(navigator.clipboard && navigator.clipboard.writeText){
      navigator.clipboard.writeText(val.textContent).then(function(){ toast("Copied to clipboard"); }, function(){ toast(val.textContent); });
    } else { toast(val.textContent); }
  });
  /* Quick start: base URL comes from where this page was served —
     the router's own origin — never a hard-coded port. */
  (function(){
    var base = window.location.origin + "/v1";
    var el = $("#baseUrlVal"); if(el) el.textContent = base;
    var code = $("#codeBaseUrl"); if(code) code.textContent = '"' + base + '"';
    var copyBtn = $("#copyBaseUrlBtn");
    if(copyBtn) copyBtn.addEventListener("click", function(){
      if(navigator.clipboard && navigator.clipboard.writeText){
        navigator.clipboard.writeText(base).then(function(){ toast("Copied to clipboard"); }, function(){ toast(base); });
      } else { toast(base); }
    });
  })();
  $("#revealKeyBtn").addEventListener("click", function(){
    toast("Raw keys are shown once when issued and never stored — the dashboard can only show the mask");
  });
  /* ---------- New router key: POST /admin/keys (M10-7 pattern) ----------
     The route exists (handleKeyCreate, server.go) — only the button
     was unwired. Name is prompted (required by the endpoint; scopes
     default to ["chat", "models"]); the operator's gateway key is
     typed fresh via keyRowGwKey, sent once as Authorization: Bearer,
     and never stored. The raw key is shown once in the rotated-key
     box, like rotate does, and never again. */
  $("#newKeyBtn").addEventListener("click", function(){
    var name = window.prompt("Name for the new router key:", "Dashboard key");
    if(name === null) return;
    name = name.trim();
    if(!name){ toast("Type a name for the new key"); return; }
    var gwKey = keyRowGwKey();
    if(!gwKey){ toast("Type your gateway key — it authorises this change and is never stored"); return; }
    var btn = this;
    btn.disabled = true;
    fetch("/admin/keys", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify({name: name})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(keyManageError(res)); return; }
      var box = $("#rotatedKeyBox");
      var val = $("#rotatedKeyVal");
      if(box && val && res.body && res.body.gateway_key){
        val.textContent = res.body.gateway_key;
        box.style.display = "block";
      }
      toast("Key issued — save it now, it is shown once");
      loadRouterKeys();
    }).catch(function(err){
      toast("Could not issue the key: " + err.message);
    }).then(function(){ btn.disabled = false; });
  });
  /* ---------- Per-row key disable / re-enable + revoke (M10-7) ----------
     Disable posts {"disabled":true/false} to /admin/keys/{id} (the
     reversible kill-switch — a disabled key 401s at once and
     re-enabling restores it). Revoke DELETEs /admin/keys/{id} with
     the typed confirmation phrase "DELETE <id>" in the body, the
     same danger-zone pattern as revoke-all. Both need the
     operator's gateway key as Authorization: Bearer — taken from
     the manage form's key field when it is filled, otherwise asked
     for with a prompt, and never stored either way. */
  function keyRowGwKey(){
    var el = $("#keyManageGwKey");
    if(el && el.value.trim()){ var v = el.value.trim(); el.value = ""; return v; }
    var typed = window.prompt("Type your gateway key — it authorises this change and is never stored");
    return typed ? typed.trim() : "";
  }
  function setKeyDisabled(keyId, disable, btn){
    if(disable && !window.confirm("Disable this key? It stops authenticating at once — every app using it gets 401 until it is re-enabled.")) return;
    var gwKey = keyRowGwKey();
    if(!gwKey){ toast("Type your gateway key — it authorises this change and is never stored"); return; }
    if(btn){ btn.disabled = true; }
    fetch("/admin/keys/" + encodeURIComponent(keyId), {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify({disabled: disable})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(keyManageError(res)); return; }
      toast(disable ? "Key disabled — it no longer authenticates" : "Key re-enabled — it authenticates again");
      loadRouterKeys();
    }).catch(function(err){
      toast("Could not update the key: " + err.message);
    }).then(function(){ if(btn){ btn.disabled = false; } });
  }
  function revokeKey(keyId, btn){
    var phrase = "DELETE " + keyId;
    var typed = window.prompt("Type " + phrase + " to permanently revoke this key. This cannot be undone — the key stops authenticating at once.");
    if(typed === null) return;
    if(typed !== phrase){ toast("Revoke cancelled — the confirmation must read exactly " + phrase); return; }
    var gwKey = keyRowGwKey();
    if(!gwKey){ toast("Type your gateway key — it authorises this change and is never stored"); return; }
    if(btn){ btn.disabled = true; }
    fetch("/admin/keys/" + encodeURIComponent(keyId), {
      method: "DELETE",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + gwKey},
      body: JSON.stringify({confirm: phrase})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){ toast(keyManageError(res)); return; }
      toast("Key revoked — it no longer authenticates");
      loadRouterKeys();
    }).catch(function(err){
      toast("Could not revoke the key: " + err.message);
    }).then(function(){ if(btn){ btn.disabled = false; } });
  }
  document.addEventListener("click", function(e){
    var tg = e.target.closest("[data-toggle-disabled]");
    if(tg){
      var keyId = tg.getAttribute("data-key-id");
      var disable = tg.textContent.trim() === "Disable";
      setKeyDisabled(keyId, disable, tg);
      return;
    }
    var rv = e.target.closest("[data-revoke]");
    if(rv){
      revokeKey(rv.getAttribute("data-key-id"), rv);
    }
  });
  $("#addCustomBtn").addEventListener("click", function(){ var m = $("#addProvMode"); if(m){ m.value = "custom"; addProvSyncMode(); } var f = $("#addProvBaseUrl"); if(f) f.focus(); });

  /* ---------- Settings ---------- */
  /* M10-14: the 5 display-only switches are gone (no B8 backend),
     replaced by read-only status lines (loadSettingsStatus below).
     The only .switch elements left are the Guardrails toggles,
     which have their own dedicated POST handler (grPostConfig). */
  /* Settings → Routing strategy: the same live global picker as the
     Strategies section (its options are built from the feed by
     renderStrategies). Changing it POSTs the real global strategy. */
  var settingsStrategySel = $("#strategySel");
  if(settingsStrategySel){
    settingsStrategySel.addEventListener("change", function(){
      saveStrategies({global_strategy: settingsStrategySel.value});
    });
  }
  /* G-02 keyboard accessibility: both dialogs in this file are plain
       <div hidden> overlays, so keyboard users get no focus management.
       These top-level helpers keep focus inside an open dialog (Tab
       trap), return focus to the invoking control on close, and no-op
       when there is nothing focusable. Design untouched. */
    var lastFocusedElement = null;
    function focusableIn(root){
      return Array.prototype.filter.call((root || document).querySelectorAll(
        'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'),
        function(el){ return !el.disabled && el.offsetParent !== null; });
    }
    function trapFocusIn(root){
      var els = focusableIn(root);
      if(!els.length) return;
      els[0].focus();
      root._focusTrap = function(e){
        if(e.key !== "Tab") return;
        var f = focusableIn(root);
        if(!f.length) return;
        var first = f[0], last = f[f.length-1];
        if(e.shiftKey && document.activeElement === first){ e.preventDefault(); last.focus(); }
        else if(!e.shiftKey && document.activeElement === last){ e.preventDefault(); first.focus(); }
      };
      root.addEventListener("keydown", root._focusTrap);
    }
    function untrapFocus(root){ if(root && root._focusTrap){ root.removeEventListener("keydown", root._focusTrap); root._focusTrap = null; } }
    function openModalWithFocus(root){ lastFocusedElement = document.activeElement; trapFocusIn(root); }
    function closeModalReturnFocus(root){ untrapFocus(root); if(lastFocusedElement && lastFocusedElement.focus){ lastFocusedElement.focus(); lastFocusedElement = null; } }
    /* ---------- Settings danger zone: real destructive actions ----------
       Both buttons open a typed-confirmation dialog and POST to a real
       Tier 2 endpoint (POST /admin/keys/revoke-all,
       POST /admin/config/reset) with the typed phrase in the body and
     the gateway key as Authorization: Bearer. The key is typed fresh
     for each action, sent once with that request, and never stored
     in the browser — the dashboard holds no key of its own. The old
     double-click-to-toast behaviour is gone: nothing here pretends
     to act. On success the live feeds refresh (keys, strategies,
     guard/bootstrap state) so the dashboard shows the new state. */
  var dangerActions = {
    revokeAll: {endpoint: "/admin/keys/revoke-all", phrase: "REVOKE ALL", title: "Revoke all router keys",
      text: "Every gateway key is revoked immediately — including the key you use for this request. Every app using this router stops working until a new first key is issued (POST /admin/bootstrap, loopback-only). This cannot be undone.",
      done: "All router keys revoked — issue a new key via bootstrap to reconnect apps"},
    reset: {endpoint: "/admin/config/reset", phrase: "RESET CONFIG", title: "Reset configuration",
      text: "All providers and their keys, all gateway keys, the budget, routing, guardrail and auto-router settings return to defaults. The listen address and data directory are kept, and usage history is NOT wiped. This cannot be undone.",
      done: "Configuration reset to defaults"}
  };
  var dangerCurrent = null;
  var dangerDialog = $("#dangerDialog");
  function dangerShowError(msg){
    var el = $("#dangerDialogError");
    el.textContent = msg; el.style.display = "block";
  }
  function dangerClose(){
    dangerCurrent = null;
    dangerDialog.hidden = true;
    $("#dangerConfirmInput").value = "";
    $("#dangerKeyInput").value = ""; /* never retain the typed key */
    $("#dangerDialogError").style.display = "none";
    closeModalReturnFocus(dangerDialog);
  }
  function dangerSyncConfirmBtn(){
    var phraseOk = dangerCurrent && $("#dangerConfirmInput").value === dangerCurrent.phrase;
    var keyOk = $("#dangerKeyInput").value.trim() !== "";
    $("#dangerConfirmBtn").disabled = !(phraseOk && keyOk);
  }
  function dangerOpen(action){
    dangerCurrent = dangerActions[action];
    if(!dangerCurrent || !dangerDialog) return;
    $("#dangerDialogTitle").textContent = dangerCurrent.title;
    $("#dangerDialogText").textContent = dangerCurrent.text;
    $("#dangerDialogPhrase").textContent = dangerCurrent.phrase;
    $("#dangerConfirmInput").value = "";
    $("#dangerKeyInput").value = "";
    $("#dangerConfirmInput").setAttribute("placeholder", dangerCurrent.phrase);
    $("#dangerDialogError").style.display = "none";
    $("#dangerConfirmBtn").disabled = true;
    $("#dangerConfirmBtn").textContent = "Confirm";
    dangerDialog.hidden = false;
    openModalWithFocus(dangerDialog);
    $("#dangerConfirmInput").focus();
  }
  $("#dangerConfirmInput").addEventListener("input", dangerSyncConfirmBtn);
  $("#dangerKeyInput").addEventListener("input", dangerSyncConfirmBtn);
  $("#dangerCancelBtn").addEventListener("click", dangerClose);
  dangerDialog.addEventListener("click", function(e){ if(e.target === dangerDialog) dangerClose(); });
  document.addEventListener("keydown", function(e){ if(e.key === "Escape" && dangerCurrent) dangerClose(); });
  $("#dangerConfirmBtn").addEventListener("click", function(){
    if(!dangerCurrent) return;
    var action = dangerCurrent;
    var btn = this;
    btn.disabled = true; btn.textContent = "Working…";
    $("#dangerDialogError").style.display = "none";
    fetch(action.endpoint, {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + $("#dangerKeyInput").value.trim()},
      body: JSON.stringify({confirm: action.phrase})
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        if(res.status === 401) msg += " — use the gateway key issued by `init` (shown once).";
        dangerShowError(msg);
        btn.disabled = false; btn.textContent = "Confirm"; dangerSyncConfirmBtn();
        return;
      }
      dangerClose();
      var done = action.done;
      if(res.body && res.body.providers_removed_from_runtime === false) done += " — restart the router for provider removal to take effect";
      toast(done);
      /* Refresh the live state the action changed: keys list,
         strategies feed (reset restores defaults), guard feed
         (bootstrap is pending again until a new key is issued). */
      loadRouterKeys(); loadStrategies(); loadGuard();
    }).catch(function(err){
      dangerShowError("Request failed: " + err.message);
      btn.disabled = false; btn.textContent = "Confirm"; dangerSyncConfirmBtn();
    });
  });
  $("#revokeAllBtn").addEventListener("click", function(){ dangerOpen("revokeAll"); });
  $("#resetBtn").addEventListener("click", function(){ dangerOpen("reset"); });
  $("#wipeDbBtn").addEventListener("click", function(){ var el = $("#dbWipeKeyInput"); if(el) el.focus(); });

  /* ---------- Global search / shortcuts ---------- */
  $("#globalSearch").addEventListener("keydown", function(e){
    if(e.key === "Enter"){
      var q = this.value.trim().toLowerCase();
      if(!q) return;
      if(q.indexOf("model") > -1 || q.indexOf("gpt") > -1 || q.indexOf("llama") > -1 || q.indexOf("claude") > -1){ go("models"); var ms = $("#modelSearch"); if(ms){ ms.value = this.value.trim(); modelQuery = q; renderModels(); } }
      else if(q.indexOf("provider") > -1 || q.indexOf("key") > -1 && q.indexOf("api") > -1){ go("providers"); }
      else if(q.indexOf("api") > -1 || q.indexOf("key") > -1){ go("keys"); }
      else if(q.indexOf("log") > -1){ go("logs"); }
      else if(q.indexOf("setting") > -1){ go("settings"); }
      else { go("models"); var ms2 = $("#modelSearch"); if(ms2){ ms2.value = this.value.trim(); modelQuery = q; renderModels(); } }
      this.value = "";
    }
  });
  /* ---------- Auto-router: live decisions only ---------- */
  /* Every decision shown here comes from GET /dashboard/auto-route
     (a prompt the operator just typed, classified live by this
     router) or GET /dashboard/auto-route/last (the most recent real
     "auto/*" request through /v1/*). Nothing is pre-filled, nothing
     is sampled: before any decision the panels read as empty. */
  var autoModel = "auto";
  $$("#autoModelSeg button").forEach(function(b){
    b.addEventListener("click", function(){
      $$("#autoModelSeg button").forEach(function(x){ x.classList.remove("on"); });
      b.classList.add("on"); autoModel = b.getAttribute("data-auto-model");
    });
  });
  var autoThreshold = $("#autoThreshold");
  function syncThresholdLabel(){
    var el = $("#autoThresholdVal");
    if(el && autoThreshold) el.textContent = Number(autoThreshold.value).toFixed(2);
  }
  if(autoThreshold){ autoThreshold.addEventListener("input", syncThresholdLabel); syncThresholdLabel(); }
  function escHtml(s){ return String(s).replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;"); }
  var autoTierNames = { coding:"Coding", chat:"Chat", reasoning:"Reasoning", "quick-qa":"Quick Q&A" };
  /* Cost + quality line for a routing decision: the resolved
     model's real blended price (operator-configured, USD per 1M
     tokens) and its measured error-free completion rate over real
     attempts. Unknown price reads as unknown (never $0); no
     attempts reads as no attempts yet (never a made-up rating).
     Quality is NOT a benchmark or a judgement of answer quality. */
  function autoCostQualityLine(dec){
    var cost;
    if(dec.model_price_known){
      var v = Number(dec.model_cost_usd_per_1m || 0);
      var shown = (v > 0 && v < 0.01) ? v.toFixed(4) : v.toFixed(2);
      cost = 'Cost <span class="mono" style="font-weight:600">$' + shown + ' / 1M tokens</span> <span style="color:var(--text-3)">(blended, cheapest pair)</span>';
    } else {
      cost = 'Cost <span style="color:var(--text-3)">price unknown — treated as neutral, never cheapest</span>';
    }
    var qual = (dec.model_quality == null)
      ? 'Quality <span style="color:var(--text-3)">no attempts yet</span>'
      : 'Quality <span class="mono" style="font-weight:600">' + Math.round(dec.model_quality * 100) + '%</span> <span style="color:var(--text-3)">measured over ' + fmtNum(dec.model_quality_samples) + ' real attempt' + (dec.model_quality_samples === 1 ? '' : 's') + ' (error-free completion rate, not a benchmark)</span>';
    /* True per-(provider, model) prices for the resolved model:
       every provider offering it, with its own price — the
       cheapest pair is marked, the rest are shown as they are
       (or as unknown). Never just the cheapest standing in for
       all of them. */
    var pairs = "";
    if(dec.model_prices && dec.model_prices.length){
      var lines = dec.model_prices.map(function(p){
        var name = escHtml(p.provider_name || p.provider || "—");
        if(!p.known) return name + ' — <span style="color:var(--text-3)">price unknown</span>';
        /* Per-1M prices render as-is via moneyPerM (CHECKLIST
           213-214 fix): the feed's input/output_usd_per_1m are
           already USD per 1M tokens, so they are NEVER multiplied
           — the previous fmtP here multiplied by 1e6, showing a
           $2/1M price as $2,000,000. Same bug class as the Models
           table fix (199-200); moneyPerM is the one formatter for
           every per-1M price on this page. */
        var src = p.source === "pair" ? "pair price" : p.source === "model" ? "model price" : "provider price";
        return name + ' — <span class="mono">' + moneyPerM(p.input_usd_per_1m) + ' in / ' + moneyPerM(p.output_usd_per_1m) + ' out per 1M</span> <span style="color:var(--text-3)">(' + src + (p.cheapest ? ', cheapest' : '') + ')</span>';
      }).join("<br/>");
      pairs = '<div style="margin-top:6px; font-size:12.5px; color:var(--text-2)">Per-provider price for ' + escHtml(dec.model || "") + ':<br/>' + lines + '</div>';
    }
    return cost + ' · ' + qual + pairs;
  }
  /* Cost-per-solved-task breakdown for an auto/code decision:
     one row per candidate (best first) with its price, solve
     rate (measured with sample count, or the documented neutral
     default when unevidenced), expected attempts, failure
     penalty and expected cost per solved task. Pool drops are
     named. Only renders when the decision carries code_scores —
     other modes never show this block. */
  function codeScoresHtml(dec){
    if(!dec.code_scores || !dec.code_scores.length) return "";
    var rows = dec.code_scores.map(function(sc, i){
      var rate = sc.evidence
        ? Math.round(Number(sc.solve_rate) * 100) + '% measured (' + (sc.samples || 0) + ' outcomes)'
        : Math.round(Number(sc.solve_rate) * 100) + '% assumed default (no evidence yet)';
      var price = sc.price_known ? '$' + Number(sc.price_usd_per_1m).toFixed(2) + ' / 1M' : 'price unknown';
      var cps = isFinite(Number(sc.cost_per_solved_task)) ? '$' + Number(sc.cost_per_solved_task).toFixed(2) : 'unknown';
      return '<div class="score-row"><span class="t"' + (i === 0 ? ' style="font-weight:700"' : '') + '>' + escHtml(sc.model) + (i === 0 ? ' ✓' : '') + '</span>' +
        '<span style="font-size:12.5px; color:var(--text-2)">' + escHtml(price) + ' · solve rate ' + escHtml(rate) + ' · ' + Number(sc.expected_attempts).toFixed(2) + ' expected attempts · penalty ' + Number(sc.failure_penalty).toFixed(2) + '</span>' +
        '<span class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(cps) + ' / solved task</span></div>';
    }).join("");
    var dropped = "";
    if(dec.code_pool_dropped){
      var parts = Object.keys(dec.code_pool_dropped).map(function(m){ return escHtml(m) + ' (' + escHtml(dec.code_pool_dropped[m]) + ')'; });
      if(parts.length) dropped = '<p style="margin:8px 0 0; font-size:12.5px; color:var(--text-2)">Pool dropped: ' + parts.join(', ') + '</p>';
    }
    var note = dec.code_no_evidence
      ? '<p style="margin:8px 0 0; font-size:12.5px; color:var(--text-2)">No task-outcome evidence yet — candidates rank at neutral 0.50.</p>'
      : '<p style="margin:8px 0 0; font-size:12.5px; color:var(--text-2)">Cost per solved task = price × expected attempts × failure penalty (penalty 1 + 2·(1 − solve rate)). A cheap model that fails pays for its retries and the penalty, so it loses to a pricier model that solves.</p>';
    return '<div style="margin-top:12px"><div style="font-size:13px; font-weight:600; margin-bottom:6px">Cost per solved task — auto/code</div>' + rows + dropped + note + '</div>';
  }
  /* Effort the provider actually received (CHECKLIST 269-270):
     the successful attempt for this decision's model in the
     latest route trace carries the effort that served it — the
     tier's effort, now that the engine stamps it onto the
     attempt. "" when the latest trace has no served attempt for
     the model (a preview, or a different request served last):
     the decision view never invents a received effort. Only
     intent decisions carry a pinned effort, so only they get a
     received-effort line. */
  function receivedEffort(dec){
    if(!dec || !dec.intent_tier || !dec.effort || !traceAttempts) return "";
    for(var i = 0; i < traceAttempts.length; i++){
      var at = traceAttempts[i];
      if(at.model === dec.model && at.outcome === "success" && at.effort) return at.effort;
    }
    return "";
  }
  /* How the tier's effort reached the provider on the served
     attempt (CHECKLIST 285-286, Vertex 303-304): the attempt's effort_forwarding
     label, humanized — "forwarded as thinking.budget_tokens=1024"
     when the operator's table supplied a budget,
     "forwarded as thinkingConfig.thinkingBudget=1024" for Gemini
     and Vertex, "not forwarded — no operator budget table" when
     the table (or the entry) was missing, "not forwarded — no
     effort control on this wire"
     for Cohere/Bedrock. "" when the latest trace has no served
     attempt for the model: the decision view never invents a
     forwarding. */
  function receivedEffortForwarding(dec){
    if(!dec || !dec.intent_tier || !dec.effort || !traceAttempts) return "";
    for(var i = 0; i < traceAttempts.length; i++){
      var at = traceAttempts[i];
      if(at.model === dec.model && at.outcome === "success" && at.effort) return at.effort_forwarding || "";
    }
    return "";
  }
  function forwardingText(fwd){
    if(!fwd) return "";
    if(fwd.indexOf("forwarded:") === 0) return "forwarded as " + fwd.slice("forwarded:".length);
    if(fwd === "not-forwarded:no-operator-budget-table") return "not forwarded — no operator budget table";
    if(fwd === "not-forwarded:no-effort-control") return "not forwarded — no effort control on this wire";
    if(fwd === "not-forwarded:vertex-out-of-scope") return "not forwarded — Vertex client not covered yet (before 303–304)";
    if(fwd === "not-forwarded:unknown-wire") return "not forwarded — unknown wire";
    return fwd;
  }
  function receivedEffortLine(dec){
    if(!dec || !dec.intent_tier || !dec.effort) return "";
    var recv = receivedEffort(dec);
    if(recv){
      var fwd = forwardingText(receivedEffortForwarding(dec));
      var fwdHtml = fwd ? ' <span style="color:var(--text-3)">(' + escHtml(fwd) + ')</span>' : "";
      return '<div style="font-size:13px; margin-bottom:10px">Provider received effort <span class="mono" style="font-weight:600">' + escHtml(recv) + '</span>' + fwdHtml + ' <span style="color:var(--text-3)">(last served attempt for ' + escHtml(dec.model || "") + ')</span></div>';
    }
    return '<div style="font-size:13px; margin-bottom:10px">Provider received effort <span class="mono" style="font-weight:600">not served yet</span> <span style="color:var(--text-3)">(no served attempt for ' + escHtml(dec.model || "") + ' in the latest trace)</span></div>';
  }
  /* Forced-reasoning policy (CHECKLIST 311-312): the latest
     served attempt for this decision's model in the trace
     carries the policy decision that set its effort — humanized
     from "forced:high:policy:auto/coding" to "Forced effort
     high — policy auto/coding", and from
     "client-override:low:policy:model-b" to "Client override low
     — policy model-b allows override". "" when no served attempt
     for the model carries a policy: the decision view never
     invents a forced effort. */
  function forcedEffortText(policy){
    if(!policy) return "";
    var parts = policy.split(":");
    if(parts.length < 4) return policy;
    if(parts[0] === "forced") return "Forced effort " + parts[1] + " — policy " + parts[3];
    if(parts[0] === "client-override") return "Client override " + parts[1] + " — policy " + parts[3] + " allows override";
    return policy;
  }
  function forcedEffortLine(dec){
    if(!dec || !dec.model || !traceAttempts) return "";
    for(var i = traceAttempts.length - 1; i >= 0; i--){
      var at = traceAttempts[i];
      if(at.model === dec.model && at.outcome === "success" && at.effort_policy){
        return '<div style="font-size:13px; margin-bottom:10px">' + escHtml(forcedEffortText(at.effort_policy)) + '</div>';
      }
    }
    return "";
  }
  function renderAutoDecision(dec){
    var host = $("#autoDecision"); if(!host || !dec) return;
    var isIntent = !!dec.intent_tier;
    var order = ["coding","chat","reasoning","quick-qa"];
    var rows = isIntent ? "" : order.map(function(t){
      var v = dec.scores ? (dec.scores[t] || 0) : 0;
      var strong = (t === dec.tier) ? ' style="font-weight:700"' : "";
      return '<div class="score-row"><span class="t"' + strong + '>' + autoTierNames[t] + '</span><span class="meter"><i style="width:' + Math.round(v * 100) + '%"></i></span><span class="v mono">' + Number(v).toFixed(3) + '</span></div>';
    }).join("");
    var chip = dec.fallback
      ? '<span class="status-chip warn"><span class="dot amber"></span> Fallback — below threshold</span>'
      : '<span class="status-chip ok"><span class="dot green"></span> Routed</span>';
    var lat = dec.latency_micros >= 1000 ? (dec.latency_micros / 1000).toFixed(2) + " ms" : dec.latency_micros + " µs";
    var heading = isIntent
      ? '<b style="font-size:15px">intent/' + escHtml(dec.intent_tier) + '</b>'
      : '<b style="font-size:15px">' + escHtml(autoTierNames[dec.tier] || dec.tier) + ' tier</b>';
    var confLine = isIntent
      ? '<span class="mono" style="font-size:12.5px; color:var(--text-2)">operator-defined mapping — no classification' + (dec.effort ? ' · effort ' + escHtml(dec.effort) : ' · no effort pinned') + '</span>'
      : '<span class="mono" style="font-size:12.5px; color:var(--text-2)">confidence ' + Number(dec.confidence).toFixed(3) + ' · threshold ' + Number(dec.threshold).toFixed(2) + '</span>';
    host.innerHTML =
      '<div style="display:flex; align-items:center; gap:10px; flex-wrap:wrap; margin-bottom:6px">' + chip +
      heading +
      confLine + '</div>' +
      '<p style="margin:6px 0 12px; font-size:13px; color:var(--text-2)">' + escHtml(dec.reason || "") + '</p>' +
      '<div style="font-size:13px; margin-bottom:10px">Resolves to model <span class="mono" style="font-weight:600">' + escHtml(dec.model || "—") + '</span>' + (dec.model ? "" : ' <span style="color:var(--text-3)">(no model configured for this tier)</span>') + '</div>' +
      receivedEffortLine(dec) +
      forcedEffortLine(dec) +
      '<div style="font-size:13px; margin-bottom:10px">' + autoCostQualityLine(dec) + '</div>' +
      rows +
      codeScoresHtml(dec) +
      (dec.learned_nudge ? (function(){
        var parts = Object.keys(dec.learned_nudge).map(function(t){
          var n = Number(dec.learned_nudge[t]);
          var s = dec.learned_samples ? (dec.learned_samples[t] || 0) : 0;
          return (autoTierNames[t] || t) + " " + (n >= 0 ? "+" : "") + n.toFixed(3) + " (" + s + " signals)";
        }).join(" · ");
        return '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">Learned weights applied: ' + escHtml(parts) + ' — from real feedback.</p>';
      })() : "") +
      (dec.learned_active && dec.learned_win_prob ? (function(){
        var parts = order.map(function(t){
          return (autoTierNames[t] || t) + " " + Math.round(Number(dec.learned_win_prob[t] || 0.5) * 100) + "%";
        }).join(" · ");
        return '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">Learned win probability: ' + escHtml(parts) + ' — from recorded outcomes.</p>';
      })() : "") +
      '<p style="margin:12px 0 0; font-size:12px; color:var(--text-3)">Decision computed in ' + lat + (isIntent ? ' — local matching only.' : ' — local matching only.') + '</p>';
    var meta = $("#autoDecisionMeta"); if(meta) meta.textContent = "Model " + autoModel + " · just now";
  }
  function autoRouteError(msg){
    var host = $("#autoDecision"); if(!host) return;
    host.innerHTML = '<p style="color:var(--red)">' + escHtml(msg) + '</p>';
  }
  function runAutoRoute(){
    var promptEl = $("#autoPrompt");
    var prompt = promptEl ? promptEl.value.trim() : "";
    var isIntent = autoModel.indexOf("intent/") === 0;
    if(!prompt && !isIntent){ toast("Type a prompt first"); if(promptEl) promptEl.focus(); return; }
    var btn = $("#autoRouteBtn"); btn.disabled = true; btn.textContent = "Routing…";
    var url = "/dashboard/auto-route?model=" + encodeURIComponent(autoModel) +
      "&prompt=" + encodeURIComponent(prompt) +
      "&threshold=" + encodeURIComponent(autoThreshold ? autoThreshold.value : "0.5");
    fetch(url).then(function(resp){
      return resp.json().then(function(dec){ return { ok: resp.ok, status: resp.status, dec: dec }; });
    }).then(function(res){
      if(!res.ok){
        // A 502 still carries a real decision (no model configured
        // for the picked tier, or an unmapped intent tier) — show
        // it, with its reason.
        if(res.dec && (res.dec.tier || res.dec.intent_tier)){ renderAutoDecision(res.dec); return; }
        throw new Error(res.dec && res.dec.error && res.dec.error.message ? res.dec.error.message : ("Request failed (" + res.status + ")"));
      }
      renderAutoDecision(res.dec);
    }).catch(function(err){
      autoRouteError(err.message || "Auto-router request failed");
    }).finally(function(){ btn.disabled = false; btn.textContent = "Route it"; });
  }
  var autoBtn = $("#autoRouteBtn");
  if(autoBtn){ autoBtn.addEventListener("click", runAutoRoute); }
  var autoPromptEl = $("#autoPrompt");
  if(autoPromptEl){ autoPromptEl.addEventListener("keydown", function(e){ if(e.key === "Enter" && (e.metaKey || e.ctrlKey)){ runAutoRoute(); } }); }
  var lastAutoDecisionId = null;
  function loadAutoLast(){
    var host = $("#autoLast"); if(!host) return;
    fetch("/dashboard/auto-route/last").then(function(r){ return r.json(); }).then(function(body){
      if(!body || !body.has_decision || !body.decision){ lastAutoDecisionId = null; return; } /* honest empty state stays */
      var dec = body.decision;
      lastAutoDecisionId = dec.id || null;
      host.innerHTML = '<div style="display:flex; align-items:center; gap:10px; flex-wrap:wrap">' +
        (dec.fallback ? '<span class="status-chip warn"><span class="dot amber"></span> Fallback</span>' : '<span class="status-chip ok"><span class="dot green"></span> Routed</span>') +
        '<b>' + escHtml(autoTierNames[dec.tier] || dec.tier) + ' tier</b>' +
        '<span class="mono" style="font-size:12.5px; color:var(--text-2)">confidence ' + Number(dec.confidence).toFixed(3) + ' · model ' + escHtml(dec.model || "—") + ' · ' + escHtml(dec.virtual_model || "") + '</span></div>' +
        '<p style="margin:8px 0 0; font-size:13px; color:var(--text-2)">' + escHtml(dec.reason || "") + '</p>' +
        receivedEffortLine(dec) +
        (dec.learned_active && dec.learned_win_prob ? '<p style="margin:8px 0 0; font-size:12.5px; color:var(--text-2)">Learned win probability: ' + escHtml(["coding","chat","reasoning","quick-qa"].map(function(t){ return (autoTierNames[t] || t) + " " + Math.round(Number(dec.learned_win_prob[t] || 0.5) * 100) + "%"; }).join(" · ")) + ' — bounded to ±0.05 per tier.</p>' : "") +
        codeScoresHtml(dec) +
        '<p style="margin:8px 0 0; font-size:13px; color:var(--text-2)">' + autoCostQualityLine(dec) + '</p>' +
        (lastAutoDecisionId ? '<div style="display:flex; gap:8px; flex-wrap:wrap; margin-top:12px"><span style="font-size:12.5px; color:var(--text-2); align-self:center">Was this routing right?</span>' +
        '<button class="btn" data-fb-signal="accept">Accept</button>' +
        '<button class="btn" data-fb-signal="edit">Edit</button>' +
        '<button class="btn" data-fb-signal="discard">Discard</button>' +
        '<button class="btn" data-fb-signal="regenerate">Regenerate</button></div>' : "");
      $$("#autoLast [data-fb-signal]").forEach(function(b){
        b.addEventListener("click", function(){ postAutoFeedback(b.getAttribute("data-fb-signal")); });
      });
    }).catch(function(){ /* leave the honest empty state */ });
  }
  loadAutoLast();

  /* ---------- Auto-router feedback: learned weights ---------- */
  /* Every number comes from GET /dashboard/feedback — real signal
     tallies from the local feedback store, zero until a signal is
     actually posted. Nothing is pre-filled: before any feedback
     the card keeps its honest "No feedback yet" state. The buttons
     on the last live decision POST one signal (accept / edit /
     discard / regenerate) against that decision's id; a decision
     has exactly one signal, so a second, different signal is a
     409 and the card says so instead of silently overwriting. */
  function loadAutoFeedback(){
    var host = $("#autoFeedback"); if(!host) return;
    fetch("/dashboard/feedback").then(function(r){ return r.json(); }).then(function(sum){
      if(!sum) return;
      var meta = $("#autoFeedbackMeta");
      if(meta) meta.textContent = (sum.enabled ? "Learning ON" : "Learning OFF") + " · " + (sum.total || 0) + " signal" + ((sum.total || 0) === 1 ? "" : "s");
      if(!sum.total){
        host.innerHTML = '<p style="color:var(--text-2)">No feedback yet — use the buttons on the last decision.</p>';
        return;
      }
      var rows = (sum.tiers || []).map(function(row){
        var w = Number(row.weight || 0);
        var status = row.active
          ? '<span class="status-chip ok"><span class="dot green"></span> Active</span>'
          : '<span class="status-chip"><span class="dot"></span> Needs ' + Math.max(0, (row.min_samples || 10) - (row.samples || 0)) + ' more</span>';
        return '<div class="score-row"><span class="t">' + escHtml(autoTierNames[row.tier] || row.tier) + '</span>' +
          '<span class="mono" style="font-size:12.5px">weight ' + (w >= 0 ? "+" : "") + w.toFixed(3) + '</span>' +
          '<span style="font-size:12.5px; color:var(--text-2)">' + (row.samples || 0) + ' signals · ' +
          (row.signals.accept || 0) + ' accept · ' + (row.signals.edit || 0) + ' edit · ' +
          (row.signals.discard || 0) + ' discard · ' + (row.signals.regenerate || 0) + ' regen</span>' +
          status + '</div>';
      }).join("");
      /* A/B evaluation (GET /dashboard/feedback eval): the
         calibrated heuristic vs the no-feedback baseline on the
         recorded traffic, 70/30 time split. The verdict is shown
         verbatim — a baseline win means learning stays off. */
      var evalHtml = "";
      if(sum.eval){
        var ev = sum.eval;
        var verdictText = ev.verdict === "feedback" ? "Feedback wins on recorded traffic"
          : ev.verdict === "baseline" ? "Baseline wins on recorded traffic — keep learning off"
          : ev.verdict === "no-flip" ? "Both policies agree on recorded traffic — learning would change nothing"
          : ev.verdict === "tie" ? "Flips are outcome-neutral — baseline kept"
          : "No evidence yet — not enough scored, signaled decisions to judge";
        evalHtml = '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)"><b>A/B:</b> ' + escHtml(verdictText) +
          ' (' + (ev.evaluated || 0) + ' evaluable decisions, ' + (ev.flips || 0) + ' flips, ' +
          (ev.avoided_per_flip >= 0 ? "+" : "") + (ev.avoided_per_flip || 0).toFixed(3) + ' outcome points per flip). ' +
          escHtml(ev.note || "") + '</p>';
      }
      host.innerHTML = rows +
        '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">Rule: min ' + (sum.min_samples || 10) + ' signals per tier, step ' + (sum.step || 0.005) + ' per net point, nudge bounded to ±' + (sum.max_nudge || 0.05) + '.' +
        (sum.enabled ? "" : ' Learning is OFF — signals are recorded but no nudge applies (enable with <span class="mono">auto_router.feedback_learned_weights</span>).') + '</p>' + evalHtml;
    }).catch(function(){ /* leave the honest empty state */ });
  }
  function postAutoFeedback(signal){
    if(!lastAutoDecisionId){ toast("No live decision to rate yet"); return; }
    var fbHeaders = adminHeaders();
    if(!fbHeaders) return;
    fetch("/dashboard/feedback", {
      method: "POST",
      headers: fbHeaders,
      body: JSON.stringify({ decision_id: lastAutoDecisionId, signal: signal })
    }).then(function(resp){
      return resp.json().then(function(body){ return { ok: resp.ok, status: resp.status, body: body }; });
    }).then(function(res){
      if(!res.ok){
        var msg = res.body && res.body.error && res.body.error.message ? res.body.error.message : ("Feedback failed (" + res.status + ")");
        toast(res.status === 409 ? "Already rated — one signal per decision" : msg);
        return;
      }
      toast("Feedback recorded: " + signal);
      loadAutoFeedback();
      loadAutoLearned();
      loadAutoCode();
    }).catch(function(err){ toast(err.message || "Feedback failed"); });
  }

  /* ---------- Learned auto-router: status + calibration ---------- */
  /* Every number comes from GET /dashboard/learned — the live
     trained model: status (off / learning / active), evidence
     count, held-out calibration error and log-loss, per-tier
     sample counts. Nothing is pre-filled: before any recorded
     outcome the card keeps its honest "No learned model yet"
     state, and a calibration error is shown as measured, never
     as a claimed accuracy. */
  function loadAutoLearned(){
    var host = $("#autoLearned"); if(!host) return;
    fetch("/dashboard/learned").then(function(r){ return r.json(); }).then(function(sum){
      if(!sum) return;
      var meta = $("#autoLearnedMeta");
      var statusChip = sum.status === "active"
        ? '<span class="status-chip ok"><span class="dot green"></span> Active</span>'
        : sum.status === "learning"
        ? '<span class="status-chip warn"><span class="dot amber"></span> Learning</span>'
        : '<span class="status-chip"><span class="dot"></span> Off</span>';
      if(meta) meta.textContent = (sum.enabled ? "Flag ON" : "Flag OFF") + " · " + (sum.evidence || 0) + " outcome" + ((sum.evidence || 0) === 1 ? "" : "s");
      if(!sum.evidence){
        host.innerHTML = '<p style="color:var(--text-2)">No learned model yet — it trains on recorded routing outcomes.</p>';
        return;
      }
      var order = ["coding","chat","reasoning","quick-qa"];
      var rows = order.map(function(t){
        var trained = sum.per_tier_trained ? !!sum.per_tier_trained[t] : false;
        var n = sum.per_tier_samples ? (sum.per_tier_samples[t] || 0) : 0;
        return '<div class="score-row"><span class="t">' + escHtml(autoTierNames[t] || t) + '</span>' +
          '<span style="font-size:12.5px; color:var(--text-2)">' + n + ' outcomes · ' +
          (trained ? 'model trained' : 'needs 10 to train') + '</span></div>';
      }).join("");
      host.innerHTML = '<div style="display:flex; align-items:center; gap:10px; flex-wrap:wrap">' + statusChip +
        '<span style="font-size:13px; color:var(--text-2)">' + escHtml(sum.gate_note || "") + '</span></div>' + rows +
        '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">Calibration (held-out ' + (sum.test_samples || 0) + ' of ' + (sum.evidence || 0) + ' outcomes, 70/30 time split): error <span class="mono">' + Number(sum.calibration_error || 0).toFixed(3) + '</span> (activates at ≤ ' + (sum.max_calibration_error || 0.15) + '), log-loss <span class="mono">' + Number(sum.log_loss || 0).toFixed(3) + '</span> vs base rate <span class="mono">' + Number(sum.base_log_loss || 0).toFixed(3) + '</span>. Evidence floor: ' + (sum.min_evidence || 50) + ' outcomes; learned contribution bounded to ±' + (sum.max_learned || 0.05) + ' per tier.' +
        (sum.enabled ? "" : ' The flag is OFF — the model trains and reports, but its predictions never apply (enable with <span class="mono">auto_router.learned_router</span>).') + '</p>';
    }).catch(function(){ /* leave the honest empty state */ });
  }
  loadAutoCode();

  /* ---------- Auto Code: live per-model task-outcome evidence ---------- */
  /* Every number comes from GET /dashboard/code-outcomes — the
     per-model tally of recorded coding-task outcomes (attempts,
     solved credit, measured solve rate or the documented neutral
     default below the evidence floor). The tally is rebuilt from
     the persisted feedback store at startup (item 265), so a
     model's measured rate survives a restart; the feed says so
     (d.persisted). Nothing is pre-filled: before any feedback
     the card keeps its honest "No outcomes yet" state. */
  function loadAutoCode(){
    var host = $("#autoCode"); if(!host) return;
    fetch("/dashboard/code-outcomes").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var meta = $("#autoCodeMeta");
      var total = (d.models || []).reduce(function(a, m){ return a + (m.attempts || 0); }, 0);
      if(meta) meta.textContent = total + " recorded outcome" + (total === 1 ? "" : "s") + " · default solve rate " + Number(d.default_solve_rate || 0.5).toFixed(2) + (d.persisted ? " · persisted across restarts" : " · in-memory only this run");
      if(!d.models || !d.models.length){
        host.innerHTML = '<p style="color:var(--text-2)">No coding outcomes yet — auto/code ranks by price until then.</p>';
        return;
      }
      var rows = d.models.map(function(m){
        var rate = m.evidence
          ? '<span class="mono" style="font-weight:600">' + Math.round(Number(m.solve_rate) * 100) + '%</span> <span style="color:var(--text-2)">measured</span>'
          : '<span class="mono">' + Math.round(Number(m.solve_rate) * 100) + '%</span> <span style="color:var(--text-2)">default (needs ' + Math.max(0, (m.min_samples || 10) - (m.attempts || 0)) + ' more for a measured rate)</span>';
        return '<div class="score-row"><span class="t">' + escHtml(m.model) + '</span>' +
          '<span style="font-size:12.5px; color:var(--text-2)">' + (m.attempts || 0) + ' outcomes · ' + Number(m.solved || 0).toFixed(1) + ' solved credit</span>' +
          '<span style="font-size:12.5px">solve rate ' + rate + '</span></div>';
      }).join("");
      host.innerHTML = rows +
        '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">Solve rate = solved credit / attempts. Measured rate applies at ' + (d.min_samples || 10) + ' outcomes; below that, default ' + Number(d.default_solve_rate || 0.5).toFixed(2) + '.</p>';
    }).catch(function(){ /* leave the honest empty state */ });
  }

  /* ---------- Intent tiers: operator-defined mappings ---------- */
  /* Every row comes from GET /dashboard/intent-tiers — the live
     (model, effort) pair per tier, or an honest "Unmapped" when
     the operator has not defined the tier. The form posts one
     tier's definition to POST /dashboard/intent-tiers; a bad
     definition is a 400 naming the problem and nothing is stored.
     Changes apply at runtime only (the feed says so); edit
     auto_router.intent_tiers in the config file to make them
     permanent. */
  function loadAutoIntent(){
    var host = $("#autoIntent"); if(!host) return;
    fetch("/dashboard/intent-tiers").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var meta = $("#autoIntentMeta");
      var mapped = (d.tiers || []).filter(function(t){ return t.mapped; }).length;
      if(meta) meta.textContent = mapped + " of " + (d.tiers || []).length + " mapped · runtime only";
      if(!d.configured){
        host.innerHTML = '<p style="color:var(--text-2)">Auto-router is not configured — add auto_router to the config.</p>';
        return;
      }
      var rows = (d.tiers || []).map(function(t){
        var state = t.mapped
          ? '<span class="mono" style="font-weight:600">' + escHtml(t.model) + '</span> <span style="color:var(--text-2)">· effort ' + escHtml(t.effort || "unset") + '</span>'
          : '<span style="color:var(--text-2)">Unmapped — requests naming it fail honestly</span>';
        return '<div class="score-row" style="align-items:center"><span class="t"><span class="mono">intent/' + escHtml(t.tier) + '</span></span>' +
          '<span style="font-size:12.5px; flex:1">' + state + '</span>' +
          '<span style="display:flex; gap:6px; align-items:center"><input class="mono" id="intent-model-' + escHtml(t.tier) + '" value="' + escHtml(t.model || "") + '" placeholder="model id" aria-label="Model for intent/' + escHtml(t.tier) + '" style="width:170px" />' +
          '<select id="intent-effort-' + escHtml(t.tier) + '" aria-label="Effort for intent/' + escHtml(t.tier) + '">' +
          ['','low','medium','high'].map(function(e){ return '<option value="' + e + '"' + ((t.effort || "") === e ? ' selected' : '') + '>' + (e || 'unset') + '</option>'; }).join("") +
          '</select><button class="btn" data-intent-save="' + escHtml(t.tier) + '">Save</button></span></div>';
      }).join("");
      host.innerHTML = rows +
        '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">' + escHtml(d.note || "") + '</p>';
      $$("#autoIntent [data-intent-save]").forEach(function(b){
        b.addEventListener("click", function(){ postIntentTier(b.getAttribute("data-intent-save")); });
      });
    }).catch(function(){ /* leave the honest empty state */ });
  }
  function postIntentTier(tier){
    var modelEl = $("#intent-model-" + tier);
    var effortEl = $("#intent-effort-" + tier);
    var model = modelEl ? modelEl.value.trim() : "";
    if(!model){ toast("A tier needs a model — type one first"); if(modelEl) modelEl.focus(); return; }
    var itHeaders = adminHeaders();
    if(!itHeaders) return;
    fetch("/dashboard/intent-tiers", {
      method: "POST",
      headers: itHeaders,
      body: JSON.stringify({ tier: tier, model: model, effort: effortEl ? effortEl.value : "" })
    }).then(function(resp){
      return resp.json().then(function(body){ return { ok: resp.ok, status: resp.status, body: body }; });
    }).then(function(res){
      if(!res.ok){
        toast(res.body && res.body.error && res.body.error.message ? res.body.error.message : ("Save failed (" + res.status + ")"));
        return;
      }
      toast("intent/" + tier + " now maps to " + model);
      loadAutoIntent();
    }).catch(function(){ toast("Save failed — the router did not answer"); });
  }

  /* ---------- Learning suggestions: evidence, approve, revert ---------- */
  /* Every number comes from GET /dashboard/suggestions — pending
     suggestions computed from the real recorded per-(task, model)
     outcomes (with their evidence counts), the stats behind them,
     and the applied-change log. Approve posts
     {"action":"approve","suggestion_id":...}; revert posts
     {"action":"revert","change_id":...}. A 409 means the state
     moved under the operator (already applied / already reverted)
     and the card says so instead of silently succeeding. */
  function loadAutoSuggestions(){
    var host = $("#autoSuggestions"); if(!host) return;
    fetch("/dashboard/suggestions").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var meta = $("#autoSuggestionsMeta");
      var total = (d.stats || []).reduce(function(a, s){ return a + (s.requests || 0); }, 0);
      if(meta) meta.textContent = (d.suggestions || []).length + " pending · " + total + " recorded outcome" + (total === 1 ? "" : "s") + " · in-memory only this run";
      var pending = (d.suggestions || []).map(function(s){
        var ev = s.evidence || {};
        var cur = ev.current || {};
        var ch = ev.challenger;
        var evidence = "current " + escHtml(cur.model || s.current_model) + ": " + (cur.requests || 0) + " requests, " +
          Math.round(Number(cur.success_rate || 0) * 100) + "% success, mean " + Math.round(Number(cur.mean_latency_ms || 0)) + " ms" +
          (ch ? " · challenger " + escHtml(ch.model) + ": " + (ch.requests || 0) + " requests, " +
            Math.round(Number(ch.success_rate || 0) * 100) + "% success, mean " + Math.round(Number(ch.mean_latency_ms || 0)) + " ms" : "");
        return '<div style="margin-bottom:12px"><div style="display:flex; gap:8px; align-items:baseline; flex-wrap:wrap"><b>' +
          (s.kind === "intent_remap" ? "Remap " + escHtml(s.task) + " → " + escHtml(s.suggested_model || "") : "Demote " + escHtml(s.current_model) + " from " + escHtml(s.task)) +
          '</b><button class="btn primary" data-sugg-approve="' + escHtml(s.id) + '">Approve</button></div>' +
          '<p style="margin:6px 0 4px; font-size:13px; color:var(--text-2)">' + escHtml(s.reason || "") + '</p>' +
          '<p style="margin:0; font-size:12.5px; color:var(--text-3)">Evidence — ' + evidence + '</p></div>';
      }).join("");
      var stats = (d.stats || []).map(function(s){
        var reasons = s.failure_reasons ? Object.keys(s.failure_reasons).map(function(k){ return escHtml(k) + " ×" + s.failure_reasons[k]; }).join(", ") : "";
        return '<div class="score-row"><span class="t">' + escHtml(s.task) + ' · <span class="mono">' + escHtml(s.model) + '</span></span>' +
          '<span style="font-size:12.5px; color:var(--text-2)">' + (s.requests || 0) + ' requests · ' + (s.successes || 0) + ' ok · ' + (s.failures || 0) + ' failed' +
          (s.effort ? ' · effort ' + escHtml(s.effort) : '') + (reasons ? ' · ' + reasons : '') + '</span>' +
          '<span class="mono" style="font-size:12.5px; font-weight:600">' + Math.round(Number(s.success_rate || 0) * 100) + '% · ' + Math.round(Number(s.mean_latency_ms || 0)) + ' ms</span></div>';
      }).join("");
      var log = (d.log || []).map(function(c){
        return '<div class="score-row"><span class="t">' + escHtml(c.kind) + ' · ' + escHtml(c.task) + '</span>' +
          '<span style="font-size:12.5px; color:var(--text-2)">' + escHtml(c.previous || "") + ' → ' + escHtml(c.new || "") +
          ' · ' + escHtml(c.applied_at || "") + (c.reverted ? ' · reverted ' + escHtml(c.reverted_at || "") : '') + '</span>' +
          (c.reverted ? '<span class="status-chip"><span class="dot"></span> Reverted</span>'
            : '<button class="btn" data-sugg-revert="' + escHtml(c.id) + '">Revert</button>') + '</div>';
      }).join("");
      host.innerHTML =
        (pending || '<p style="color:var(--text-2)">No suggestions pending — ' + ((d.stats || []).length ? 'each side needs ' + (d.min_samples || 10) + ' requests.' : 'serve requests through auto/* first.') + '</p>') +
        (stats ? '<div style="font-size:13px; font-weight:600; margin:14px 0 6px">Recorded outcomes — per (task, model)</div>' + stats : "") +
        (log ? '<div style="font-size:13px; font-weight:600; margin:14px 0 6px">Applied changes — this run</div>' + log : "") +
        '<p style="margin:12px 0 0; font-size:12.5px; color:var(--text-2)">' + escHtml(d.rules || "") + '</p>';
      $$("#autoSuggestions [data-sugg-approve]").forEach(function(b){
        b.addEventListener("click", function(){ postSuggestionAction("approve", b.getAttribute("data-sugg-approve"), ""); });
      });
      $$("#autoSuggestions [data-sugg-revert]").forEach(function(b){
        b.addEventListener("click", function(){ postSuggestionAction("revert", "", b.getAttribute("data-sugg-revert")); });
      });
    }).catch(function(){ /* leave the honest empty state */ });
  }
  function postSuggestionAction(action, suggestionId, changeId){
    var body = { action: action };
    if(suggestionId) body.suggestion_id = suggestionId;
    if(changeId) body.change_id = changeId;
    var sgHeaders = adminHeaders();
    if(!sgHeaders) return;
    fetch("/dashboard/suggestions", {
      method: "POST",
      headers: sgHeaders,
      body: JSON.stringify(body)
    }).then(function(resp){
      return resp.json().then(function(b){ return { ok: resp.ok, status: resp.status, body: b }; });
    }).then(function(res){
      if(!res.ok){
        toast(res.body && res.body.error && res.body.error.message ? res.body.error.message : (action + " failed (" + res.status + ")"));
        return;
      }
      toast(action === "approve" ? "Suggestion applied" : "Change reverted");
      loadAutoSuggestions(); loadAutoIntent();
    }).catch(function(){ toast(action + " failed — the router did not answer"); });
  }

  /* ---------- Coalescing: live counters only ---------- */
  /* Every number comes from GET /dashboard/coalescing — real
     counters from the engine's single-flight group, zero until
     identical requests actually share a flight. Nothing is
     pre-filled: before any coalesced request the tiles read 0 and
     the detail panel keeps its honest empty state. */
  function fmtNum(n){ return Number(n || 0).toLocaleString("en-US"); }
  function loadCoalescing(){
    fetch("/dashboard/coalescing").then(function(r){ return r.json(); }).then(function(s){
      if(!s) return;
      var shared = $("#coalShared"); if(shared) shared.textContent = fmtNum(s.shared_calls);
      var avoided = $("#coalAvoided"); if(avoided) avoided.textContent = fmtNum(s.upstream_avoided);
      var saved = $("#coalSaved"); if(saved) saved.textContent = fmtNum(s.quota_saved_calls);
      var meta = $("#coalMeta");
      if(meta) meta.textContent = (s.in_flight > 0 ? s.in_flight + " flight" + (s.in_flight === 1 ? "" : "s") + " in flight · " : "") + fmtNum(s.requests) + " coalescable request" + (s.requests === 1 ? "" : "s") + " · " + fmtNum(s.flights) + " flight" + (s.flights === 1 ? "" : "s");
      var detail = $("#coalDetail");
      if(detail && (s.requests > 0 || s.shared_calls > 0)){
        detail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Leader flights so far: <b class="mono" style="color:var(--text)">' + fmtNum(s.flights) + '</b> · waiters served from a shared flight: <b class="mono" style="color:var(--text)">' + fmtNum(s.shared_calls) + '</b> · flights running right now: <b class="mono" style="color:var(--text)">' + fmtNum(s.in_flight) + '</b>. </p>';
      }
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  var coalBtn = $("#coalRefreshBtn");
  if(coalBtn){ coalBtn.addEventListener("click", loadCoalescing); }
  /* Refresh while the section is open, so a burst of identical
     requests shows up without reopening the page. */
  setInterval(function(){
    var v = $("#view-coalescing");
    if(v && v.classList.contains("on")) loadCoalescing();
  }, 5000);

  /* ---------- Cache page (M10-10) ----------
     Live from GET /api/cache/stats (exact + semantic layers, totals,
     savings, coalescing) and DELETE /api/cache (flush). No number is
     shown that the feed did not provide: hit rate is null until the
     first lookup, and tokens saved / cost saved stay "—" with the
     feed's savings_note when no savings recorder is wired
     (memory-only cache) — never a fabricated savings figure. The
     cache-write cost is the exact tier-priced number where the feed
     provides it; the 1.25×–2.5× band survives only as a labelled
     estimate where the feed does not. */
  /* M10-10-PURE-START */
  function cachePageHitRate(hits, misses){
    hits = Number(hits || 0); misses = Number(misses || 0);
    var total = hits + misses;
    if(total === 0) return null;
    return hits / total;
  }
  /* One row per layer the feed actually reports, plus the totals row
     when the feed carries one. A layer the feed omits is absent,
     never a zero-filled row. */
  function cachePageLayerRows(d){
    d = d || {};
    var rows = [];
    var defs = [["exact", "Exact"], ["semantic", "Semantic"]];
    for(var i = 0; i < defs.length; i++){
      var layer = d[defs[i][0]];
      if(!layer) continue;
      rows.push({key: defs[i][0], label: defs[i][1],
        entries: Number(layer.entries || 0), bytes: Number(layer.bytes || 0),
        hits: Number(layer.hits || 0), misses: Number(layer.misses || 0),
        hitRatio: (layer.hit_ratio == null ? null : Number(layer.hit_ratio))});
    }
    if(d.totals){
      rows.push({key: "totals", label: "Total",
        entries: Number(d.totals.entries || 0), bytes: Number(d.totals.bytes || 0),
        hits: Number(d.totals.hits || 0), misses: Number(d.totals.misses || 0),
        hitRatio: (d.totals.hit_ratio == null ? null : Number(d.totals.hit_ratio))});
    }
    return rows;
  }
  /* M10-10-PURE-END */
  function loadCachePage(){
    fetch("/api/cache/stats").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var tot = d.totals || {};
      var hits = Number(tot.hits || 0), misses = Number(tot.misses || 0);
      var rate = cachePageHitRate(hits, misses);
      var rateEl = $("#cachePageHitRate");
      if(rateEl) rateEl.textContent = (rate == null ? "—" : (rate * 100).toFixed(1) + "%");
      var hitsEl = $("#cachePageHits"); if(hitsEl) hitsEl.textContent = fmtNum(hits);
      var missEl = $("#cachePageMisses"); if(missEl) missEl.textContent = fmtNum(misses);
      var note = $("#cachePageHitNote");
      if(note) note.textContent = (rate == null ? "No cache lookups yet" : fmtNum(hits) + " hits · " + fmtNum(misses) + " misses since server start");
      var meta = $("#cachePageMeta");
      if(meta) meta.textContent = fmtNum(tot.entries || 0) + " entries · " + fmtBytes(tot.bytes || 0);
      var rows = cachePageLayerRows(d);
      var body = $("#cachePageLayersBody");
      if(body){
        body.innerHTML = "";
        rows.forEach(function(row){
          var tr = document.createElement("tr");
          if(row.key === "totals") tr.style.fontWeight = "600";
          tr.innerHTML =
            '<td>' + escHtml(row.label) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.entries) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtBytes(row.bytes) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.hits) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.misses) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (row.hitRatio == null ? "—" : (row.hitRatio * 100).toFixed(1) + "%") + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#cachePageEmpty");
      if(empty) empty.style.display = (rows.length === 0 || Number(tot.entries || 0) === 0) ? "block" : "none";
      /* Savings: shown only when the feed carries a savings block.
         Otherwise the values stay "—" and the feed's savings_note
         (or the honest fallback) explains why — never a number. */
      var savTok = $("#cachePageSavingsTokens"), savCost = $("#cachePageSavingsCost"), savNote = $("#cachePageSavingsNote");
      if(d.savings){
        if(savTok) savTok.textContent = fmtNum(d.savings.tokens_saved);
        if(savCost) savCost.textContent = fmtMoney4(d.savings.cost_saved_usd);
        if(savNote) savNote.textContent = "Measured by the persistent cache's savings recorder since server start (" + fmtNum(d.savings.hits) + " recorded cache hits).";
      } else {
        if(savTok) savTok.textContent = "—";
        if(savCost) savCost.textContent = "—";
        if(savNote) savNote.textContent = d.savings_note || "Savings are not measured here — no savings recorder is wired (memory-only cache).";
      }
      var coal = $("#cachePageCoalescing");
      if(coal){
        if(d.coalescing){
          var c = d.coalescing;
          coal.textContent = fmtNum(c.requests) + " coalescable requests · " + fmtNum(c.flights) + " flights · " + fmtNum(c.shared) + " shared · " + fmtNum(c.upstream_avoided) + " upstream calls avoided";
        } else {
          coal.textContent = "No coalescing counters reported.";
        }
      }
      var se = d.semantic_embeddings;
      var ne = $("#cachePageNeuralEmbeds"); var bw = $("#cachePageBagOfWordsEmbeds"); var fb = $("#cachePageNeuralFallbacks"); var note = $("#cachePageEmbeddingNote"); var emeta = $("#cachePageEmbeddingMeta");
      if(se){
        if(ne) ne.textContent = fmtNum(se.neural_embeds || 0);
        if(bw) bw.textContent = fmtNum(se.bag_of_words_embeds || 0);
        if(fb) fb.textContent = fmtNum(se.neural_fallbacks || 0);
        if(note){
          var configured = se.neural_configured ? "neural embeddings configured (" + (se.neural_model || "—") + ")" : "no neural embedding provider configured";
          note.textContent = configured + " · " + fmtNum(se.neural_embeds || 0) + " neural · " + fmtNum(se.bag_of_words_embeds || 0) + " bag-of-words · " + fmtNum(se.neural_fallbacks || 0) + " fallbacks";
        }
        if(emeta) emeta.textContent = fmtNum(se.neural_embeds || 0) + " neural · " + fmtNum(se.bag_of_words_embeds || 0) + " bag-of-words · " + fmtNum(se.neural_fallbacks || 0) + " fallbacks";
      } else {
        if(ne) ne.textContent = "—";
        if(bw) bw.textContent = "—";
        if(fb) fb.textContent = "—";
        if(note) note.textContent = "No vector-source split reported — semantic cache layer not reporting embeddings.";
        if(emeta) emeta.textContent = "No vector-source split reported.";
      }
      var st = $("#cachePageStatus"); if(st) st.style.display = "none";
    }).catch(function(){
      var st = $("#cachePageStatus");
      if(st){ st.style.display = "block"; st.textContent = "Could not load cache stats — the feed did not answer. Values above are stale or empty, not measured."; }
      var em = $("#cachePageEmbeddingMeta");
      if(em) em.textContent = "Vector-source split unavailable — the stats feed did not answer.";
    });
  }
  /* Flush: confirmed, admin-keyed via the shared helper, per-layer
     eviction counts from the DELETE response. Layers the backend
     could not flush are reported with its reason, never as flushed. */
  function flushCachePage(){
    if(!window.confirm("Flush the whole gateway cache?\n\nThis clears the exact, semantic and reasoning layers. Cached answers are discarded and cannot be restored.")) return;
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/api/cache", {method: "DELETE", headers: headers}).then(function(r){ return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; }); }).then(function(res){
      var el = $("#cachePageFlushResult");
      if(!el) return;
      el.style.display = "block";
      if(!res.ok){
        el.textContent = "Flush failed (" + res.status + "): " + ((res.body && res.body.error) || "the server refused the flush.");
        return;
      }
      var b = res.body || {};
      var ev = b.evicted || {};
      var parts = ["exact " + fmtNum(ev.exact), "semantic " + fmtNum(ev.semantic), "reasoning " + fmtNum(ev.reasoning)];
      var text = "Flushed " + fmtNum(b.total_evicted) + " entries (" + parts.join(" · ") + ").";
      var notes = b.notes || {};
      var noteKeys = Object.keys(notes);
      if(noteKeys.length){
        text += " Not flushed: " + noteKeys.map(function(k){ return k + " — " + notes[k]; }).join("; ");
      }
      el.textContent = text;
      loadCachePage();
    }).catch(function(){
      var el = $("#cachePageFlushResult");
      if(el){ el.style.display = "block"; el.textContent = "Flush failed: the server did not answer."; }
    });
  }
  var cachePageRefreshBtn = $("#cachePageRefreshBtn");
  if(cachePageRefreshBtn){ cachePageRefreshBtn.addEventListener("click", loadCachePage); }
  var cachePageFlushBtn = $("#cachePageFlushBtn");
  if(cachePageFlushBtn){ cachePageFlushBtn.addEventListener("click", flushCachePage); }
  /* Refresh while the section is open, so a flush or a burst of
     cacheable traffic shows up without reopening the page. */
  setInterval(function(){
    var v = $("#view-cache");
    if(v && v.classList.contains("on")) loadCachePage();
  }, 5000);

  /* ---------- M10-11 Resilience + Health (read-only content — breaker reset, settings and per-model cooldown controls below) ---------- */
  /* M10-11-PURE-START */
  /* Pure helpers, driven under node in dashboard_m10_11_test.go.
     They normalise feed values for display only: no state is ever
     derived or invented here — an unprobed provider stays unknown,
     and a missing uptime stays null (rendered as "—"). */
  function m10_11FormatUptime(sec){
    if(sec == null || isNaN(Number(sec)) || Number(sec) < 0) return null;
    var s = Math.floor(Number(sec));
    var h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), ss = s % 60;
    if(h > 0) return h + "h " + m + "m";
    if(m > 0) return m + "m " + ss + "s";
    return ss + "s";
  }
  function m10_11BreakerCounts(breakers){
    var out = {total: 0, open: 0, closed: 0, unknown: 0};
    (breakers || []).forEach(function(b){
      out.total++;
      if(b && b.open) out.open++;
      var st = (b && b.state) ? String(b.state).toUpperCase() : "UNKNOWN";
      if(st === "CLOSED") out.closed++;
      else if(st === "UNKNOWN") out.unknown++;
    });
    return out;
  }
  function m10_11ReadinessCounts(caps){
    var out = {total: 0, ready: 0, notReady: 0, unknown: 0};
    (caps || []).forEach(function(c){
      out.total++;
      if(!c || !c.known) out.unknown++;
      else if(c.ready) out.ready++;
      else out.notReady++;
    });
    return out;
  }
  function m10_11BreakerStateLabel(b){
    if(!b || !b.state) return "unknown";
    return String(b.state).toLowerCase();
  }
  /* M10-11-PURE-END */
  /* M10-11b-PURE-START */
  /* Pure B6 helpers (M10-11b): request bodies and the per-model
     DELETE path. The model id contains a slash ("openai/gpt-5"),
     so the path encodes each slash-separated segment and keeps
     the slashes — the server route is DELETE
     /api/resilience/cooldowns/{model...}. */
  function m10_11bCooldownPath(model){
    return "/api/resilience/cooldowns/" + String(model || "").split("/").map(function(seg){ return encodeURIComponent(seg); }).join("/");
  }
  function m10_11bResetRequestBody(provider, all){
    if(all) return {all: true};
    return {provider: provider};
  }
  function m10_11bSettingsPatchBody(mode){
    return {cooldown_mode: mode};
  }
  /* M10-11b-PURE-END */
  /* Resilience is admin-scoped (guard.go: GET /api/resilience needs
     the admin scope), so the first load tries without a key and the
     needs-key card offers a keyed retry through the shared
     adminHeaders() helper — the same pattern the Combos view uses.
     The Health feeds are auth-exempt, so they load with a plain
     fetch. The Health feeds are auth-exempt, so they load with a plain
     fetch. The Resilience KPIs, breaker/cooling tables and Hedge card
     stay read-only; the B6 writes live below in this same block
     (m10_11b*): breaker reset, the global cooldown-mode PATCH and
     the per-model cooldown set/clear — every one through the shared
     adminHeaders() helper, every result shown from the live
     response. The Cooldown link only navigates to the Cooldown
     section, which keeps its own controls. */
  var m10_11ResilienceKeyed = false;
  /* M10-11b (B6): null = the settings feed has not loaded yet, so
     reset availability is still unknown and the buttons stay
     enabled — the endpoint answers honestly either way. */
  var m10_11bResetSupported = null;
  var m10_11bSettingsLoaded = false;
  function m10_11LoadResilience(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return;
    }
    var opts = headers ? {headers: headers} : undefined;
    fetch("/api/resilience", opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("HTTP " + r.status); e.auth = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      m10_11ResilienceKeyed = !!useKey;
      m10_11RenderResilience(d || {});
      /* First keyed load also pulls the settings feed with these
         same headers — one key read serves both feeds, and later
         refreshes never re-render the settings form while the
         operator is choosing (see m10_11bSettingsLoaded). */
      if(headers && !m10_11bSettingsLoaded) m10_11bLoadSettingsWith(headers);
      var key = $("#m10_11ResilienceKey"); if(key) key.style.display = "none";
      var st = $("#m10_11ResilienceStatus"); if(st) st.style.display = "none";
    }).catch(function(err){
      var key = $("#m10_11ResilienceKey");
      if(key) key.style.display = (err && err.auth) ? "block" : "none";
      if(!err || !err.auth){
        var st = $("#m10_11ResilienceStatus");
        if(st){ st.style.display = "block"; st.textContent = "Could not load resilience state — the feed did not answer. Values above are stale or empty, not measured."; }
      }
    });
  }
  function m10_11RenderResilience(d){
    var breakers = Array.isArray(d.breakers) ? d.breakers : [];
    var cooling = Array.isArray(d.cooling) ? d.cooling : [];
    var counts = m10_11BreakerCounts(breakers);
    var openEl = $("#m10_11ResilienceOpen");
    if(openEl) openEl.textContent = fmtNum(counts.open);
    var openNote = $("#m10_11ResilienceOpenNote");
    if(openNote) openNote.textContent = counts.total === 0 ? "No traffic yet" : fmtNum(counts.open) + " of " + fmtNum(counts.total) + " breakers open";
    var coolEl = $("#m10_11ResilienceCooling");
    if(coolEl) coolEl.textContent = fmtNum(cooling.length);
    var coolNote = $("#m10_11ResilienceCoolingNote");
    if(coolNote) coolNote.textContent = cooling.length === 0 ? "No traffic yet" : fmtNum(cooling.length) + " target" + (cooling.length === 1 ? "" : "s") + " cooling";
    var modeEl = $("#m10_11ResilienceMode");
    if(modeEl) modeEl.textContent = d.cooldown_mode ? d.cooldown_mode : "—";
    var meta = $("#m10_11ResilienceMeta");
    if(meta) meta.textContent = fmtNum(counts.total) + " breaker" + (counts.total === 1 ? "" : "s") + " · " + fmtNum(cooling.length) + " cooling · engine " + (d.engine_available ? "available" : "unavailable");
    var body = $("#m10_11ResilienceBreakersBody");
    if(body){
      body.innerHTML = "";
      breakers.forEach(function(b){
        var tr = document.createElement("tr");
        var state = m10_11BreakerStateLabel(b);
        var capsule = state === "open"
          ? '<span class="status-chip warn"><span class="dot amber"></span> Open</span>'
          : state === "closed"
          ? '<span class="status-chip ok"><span class="dot green"></span> Closed</span>'
          : state === "unknown"
          ? '<span class="status-chip off"><span class="dot grey"></span> Unknown</span>'
          : '<span class="status-chip warn"><span class="dot amber"></span> ' + escHtml(state) + '</span>';
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(b.provider || "—") + (b.name ? ' <span style="color:var(--text-2)">' + escHtml(b.name) + '</span>' : "") + '</td>' +
          '<td>' + capsule + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(b.consecutive_failures) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(b.threshold) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(b.trips) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + (b.remaining_seconds ? fmtNum(b.remaining_seconds) + "s" : "—") + '</td>' +
          '<td style="font-size:12.5px; color:var(--text-2)">' + escHtml(b.last_reason || "—") + '</td>';
        /* M10-11b (B6): per-row reset. Unknown rows have no breaker
           state to reset, and rows are disabled outright when the
           settings feed says this engine cannot reset — the button
           never pretends a reset will work. The provider id is set
           through the DOM property, never interpolated into HTML. */
        var resetTd = document.createElement("td");
        var resetBtn = document.createElement("button");
        resetBtn.type = "button";
        resetBtn.className = "btn small";
        resetBtn.textContent = "Reset";
        resetBtn.setAttribute("data-m10-11b-reset", b.provider || "");
        if(!b.provider || state === "unknown"){
          resetBtn.disabled = true;
          resetBtn.title = "No breaker state to reset for this provider";
        } else if(m10_11bResetSupported === false){
          resetBtn.disabled = true;
          resetBtn.title = "Breaker reset is not available on this engine";
        } else {
          resetBtn.addEventListener("click", function(){ m10_11bResetBreaker(b.provider, resetBtn); });
        }
        resetTd.appendChild(resetBtn);
        tr.appendChild(resetTd);
        body.appendChild(tr);
      });
    }
    var empty = $("#m10_11ResilienceBreakersEmpty");
    if(empty) empty.style.display = breakers.length === 0 ? "block" : "none";
    var cbody = $("#m10_11ResilienceCoolingBody");
    if(cbody){
      cbody.innerHTML = "";
      cooling.forEach(function(c){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(c.provider || "—") + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(c.key_id || "—") + '</td>' +
          '<td style="font-size:12.5px">' + escHtml(c.mode || "—") + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + (c.remaining_seconds ? fmtNum(c.remaining_seconds) + "s" : "—") + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(c.failures) + '</td>' +
          '<td style="font-size:12.5px">' + (c.demoted ? "Yes" : "No") + '</td>';
        cbody.appendChild(tr);
      });
    }
    var cempty = $("#m10_11ResilienceCoolingEmpty");
    if(cempty) cempty.style.display = cooling.length === 0 ? "block" : "none";
    var hedge = $("#m10_11ResilienceHedge");
    if(hedge){
      if(d.hedge){
        hedge.textContent = "Hedge status: " + (d.hedge.status || "unknown") + " — " + (d.hedge.reason || "no hedge counter is exposed.") + " Largest hedgeable body: " + fmtBytes(d.hedge.max_body_bytes || 0) + ".";
      } else {
        hedge.textContent = "Hedge status: unknown — no hedge counter is exposed.";
      }
    }
    var note = $("#m10_11ResilienceNote");
    if(note) note.textContent = d.note || "";
  }
  function m10_11LoadHealth(){
    fetch("/dashboard/memstats").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var up = m10_11FormatUptime(d.uptime_seconds);
      var upEl = $("#m10_11HealthUptime"); if(upEl) upEl.textContent = up == null ? "—" : up;
      var heapEl = $("#m10_11HealthHeap"); if(heapEl) heapEl.textContent = fmtBytes(Math.round(Number(d.heap_alloc_mib || 0) * 1024 * 1024));
      var rssEl = $("#m10_11HealthRSS"); if(rssEl) rssEl.textContent = d.rss_available ? fmtBytes(Math.round(Number(d.rss_mib || 0) * 1024 * 1024)) : "—";
      var goEl = $("#m10_11HealthGoroutines"); if(goEl) goEl.textContent = fmtNum(d.goroutines);
      var gcEl = $("#m10_11HealthGCPause");
      if(gcEl) gcEl.textContent = (d.gc_pause_total_ms == null ? "—" : (Number(d.gc_pause_total_ms) >= 1000 ? (Number(d.gc_pause_total_ms) / 1000).toFixed(2) + " s" : Math.round(Number(d.gc_pause_total_ms)) + " ms"));
      var gcNote = $("#m10_11HealthGCNote");
      if(gcNote) gcNote.textContent = fmtNum(d.num_gc) + " GC cycles · last pause " + (d.gc_pause_last_ms == null ? "—" : Math.round(Number(d.gc_pause_last_ms) * 100) / 100 + " ms");
      var inEl = $("#m10_11HealthInFlight");
      if(inEl) inEl.textContent = d.in_flight_available ? fmtNum(d.in_flight) : "—";
      var reqNote = $("#m10_11HealthRequestsNote");
      if(reqNote) reqNote.textContent = Number(d.requests_total || 0) === 0 ? "No traffic yet" : fmtNum(d.requests_total) + " requests since start";
    }).catch(function(){
      var st = $("#m10_11HealthStatus");
      if(st){ st.style.display = "block"; st.textContent = "Could not load process health — the memstats feed did not answer. Values above are stale or empty, not measured."; }
    });
    fetch("/dashboard/readiness").then(function(r){ return r.json(); }).then(function(d){
      var caps = (d && Array.isArray(d.capabilities)) ? d.capabilities : [];
      var counts = m10_11ReadinessCounts(caps);
      var meta = $("#m10_11HealthReadinessMeta");
      if(meta) meta.textContent = fmtNum(counts.ready) + " ready · " + fmtNum(counts.notReady) + " not ready · " + fmtNum(counts.unknown) + " unknown";
      var body = $("#m10_11HealthReadinessBody");
      if(body){
        body.innerHTML = "";
        caps.forEach(function(c){
          var tr = document.createElement("tr");
          var chip = (!c || !c.known)
            ? '<span class="status-chip off"><span class="dot grey"></span> Unknown</span>'
            : c.ready
            ? '<span class="status-chip ok"><span class="dot green"></span> Ready</span>'
            : '<span class="status-chip warn"><span class="dot amber"></span> Not ready</span>';
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml((c && c.name) || "—") + '</td>' +
            '<td>' + chip + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + ((c && c.retry_after_seconds) ? fmtNum(c.retry_after_seconds) + "s" : "—") + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#m10_11HealthReadinessEmpty");
      if(empty) empty.style.display = caps.length === 0 ? "block" : "none";
    }).catch(function(){
      var st = $("#m10_11HealthStatus");
      if(st){ st.style.display = "block"; st.textContent = "Could not load readiness — the feed did not answer. Values above are stale or empty, not measured."; }
    });
    fetch("/dashboard/benchmark").then(function(r){ return r.json(); }).then(function(d){
      var meta = $("#m10_11HealthBenchMeta");
      var body = $("#m10_11HealthBenchBody");
      var empty = $("#m10_11HealthBenchEmpty");
      var note = $("#m10_11HealthBenchNote");
      if(!d || !d.recorded){
        if(meta) meta.textContent = "No run recorded";
        if(body) body.innerHTML = "";
        if(empty) empty.style.display = "block";
        if(note) note.textContent = (d && d.note) || "No benchmark run recorded yet.";
        return;
      }
      if(meta) meta.textContent = (d.date || "undated") + " · " + (d.rig_os || "?") + " · " + fmtNum(d.rig_cpus) + " CPUs" + (d.rig_cpu_model ? " · " + d.rig_cpu_model : "");
      if(empty) empty.style.display = "none";
      if(note) note.textContent = "Ready " + (d.ready_healthz_ms == null ? "—" : d.ready_healthz_ms + " ms") + " · idle " + (d.idle_mb == null ? "—" : d.idle_mb + " MB") + (d.ready_met ? " · ready target met" : "") + (d.idle_met ? " · idle target met" : "") + (d.note ? " — " + d.note : "");
      if(body){
        body.innerHTML = "";
        (Array.isArray(d.passes) ? d.passes : []).forEach(function(p){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">Pass ' + fmtNum(p.pass) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (p.added_latency_p50_ms == null ? "—" : p.added_latency_p50_ms + " ms") + '</td>' +
            '<td style="font-size:12.5px">' + (p.added_latency_met ? "Met" : "Missed") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (p.rps_ok == null ? "—" : p.rps_ok) + '</td>' +
            '<td style="font-size:12.5px">' + (p.rps_met ? "Met" : "Missed") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.errors) + " / " + fmtNum(p.completed) + '</td>';
          body.appendChild(tr);
        });
      }
    }).catch(function(){
      var st = $("#m10_11HealthStatus");
      if(st){ st.style.display = "block"; st.textContent = "Could not load the benchmark — the feed did not answer. Values above are stale or empty, not measured."; }
    });
    /* Health-history ring: shown only when the feed carries recorded
       runs; an unrecorded history is an honest empty state, never
       synthesised rows. */
    fetch("/dashboard/benchmark/history").then(function(r){ return r.json(); }).then(function(d){
      var runs = (d && d.recorded && Array.isArray(d.runs)) ? d.runs : [];
      var body = $("#m10_11HealthHistoryBody");
      if(body){
        body.innerHTML = "";
        runs.forEach(function(run){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(run.file || "—") + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(run.date || "—") + '</td>' +
            '<td style="font-size:12.5px">' + escHtml(run.kind || "—") + (run.clean ? " · clean" : "") + '</td>' +
            '<td style="font-size:12.5px">' + escHtml(run.verdict || "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum((run.passes || []).length) + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#m10_11HealthHistoryEmpty");
      if(empty) empty.style.display = runs.length === 0 ? "block" : "none";
      var skipped = (d && Array.isArray(d.skipped)) ? d.skipped : [];
      if(skipped.length){
        var st = $("#m10_11HealthStatus");
        if(st){ st.style.display = "block"; st.textContent = fmtNum(skipped.length) + " recorded history file" + (skipped.length === 1 ? " was" : "s were") + " skipped (unreadable or corrupt) — the runs above are the recorded files only."; }
      }
    }).catch(function(){
      var st = $("#m10_11HealthStatus");
      if(st){ st.style.display = "block"; st.textContent = "Could not load benchmark history — the feed did not answer."; }
    });
  }
    /* Lane G8: persistent terminal credential states. Read through
       adminGetHeaders (no key -> the server's 401 shows the hint),
       clear through adminHeaders (writes need the operator key). */
    function terminalCredsLoad(useKey){
      var headers = useKey ? adminGetHeaders() : null;
      var opts = headers ? {headers: headers} : undefined;
      fetch("/api/terminal-credentials", opts).then(function(r){
        if(r.status === 401 || r.status === 403){ var e = new Error("HTTP " + r.status); e.auth = true; throw e; }
        if(!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      }).then(function(d){
        terminalCredsRender((d && Array.isArray(d.terminal_credentials)) ? d.terminal_credentials : []);
        m10_11bStatus("#terminalCredsStatus", "", false);
      }).catch(function(err){
        m10_11bStatus("#terminalCredsStatus", (err && err.auth) ? "Terminal credentials need an admin gateway key — type it in the sidebar Operator key field, then Load." : "Could not load terminal credentials — the feed did not answer.", true);
        var meta = $("#terminalCredsMeta"); if(meta) meta.textContent = "Not loaded";
      });
    }
    function terminalCredsRender(list){
      var body = $("#terminalCredsBody");
      if(body){
        body.innerHTML = "";
        list.forEach(function(t){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(t.provider_id || "—") + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(t.key_id || "—") + '</td>' +
            '<td style="font-size:12.5px"><span class="status-chip warn">' + escHtml(t.state || "—") + '</span></td>' +
            '<td style="font-size:12.5px; color:var(--text-2)">' + escHtml(t.reason || "—") + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(t.since || "—") + '</td>';
          var td = document.createElement("td");
          var btn = document.createElement("button");
          btn.type = "button"; btn.className = "btn small"; btn.textContent = "Clear";
          btn.setAttribute("data-terminal-clear", t.provider_id || "");
          btn.addEventListener("click", function(){ terminalCredsClear(t.provider_id || "", t.key_id || "", btn); });
          td.appendChild(btn); tr.appendChild(td); body.appendChild(tr);
        });
      }
      var empty = $("#terminalCredsEmpty"); if(empty) empty.style.display = list.length === 0 ? "block" : "none";
      var meta = $("#terminalCredsMeta"); if(meta) meta.textContent = fmtNum(list.length) + " terminal credential" + (list.length === 1 ? "" : "s");
    }
    function terminalCredsClear(providerID, keyID, btn){
      var headers = adminHeaders(); if(!headers) return;
      if(btn){ btn.disabled = true; }
      var payload = keyID ? {provider_id: providerID, key_id: keyID} : {provider_id: providerID};
      fetch("/api/terminal-credentials/clear", {method: "POST", headers: headers, body: JSON.stringify(payload)}).then(function(r){
        if(!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      }).then(function(d){
        toast("Terminal credential cleared: " + (providerID || "?") + (keyID ? "/" + keyID : ""));
        terminalCredsLoad(true);
      }).catch(function(err){
        if(btn){ btn.disabled = false; }
        m10_11bStatus("#terminalCredsStatus", "Clear failed (" + err.message + ").", true);
      });
    }
    function terminalCredsClearAll(){
      if(!window.confirm("Clear every terminal credential state? Dead keys will be retried until they are reclassified.")) return;
      var headers = adminHeaders(); if(!headers) return;
      var btn = $("#terminalCredsClearAllBtn"); if(btn) btn.disabled = true;
      fetch("/api/terminal-credentials/clear", {method: "POST", headers: headers, body: JSON.stringify({all: true})}).then(function(r){
        if(!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      }).then(function(d){
        toast("Cleared " + ((d && d.cleared) || 0) + " terminal credential state(s)");
        if(btn) btn.disabled = false;
        terminalCredsLoad(true);
      }).catch(function(err){
        if(btn) btn.disabled = false;
        m10_11bStatus("#terminalCredsStatus", "Clear-all failed (" + err.message + ").", true);
      });
    }
    var terminalCredsLoadBtn = $("#terminalCredsLoadBtn");
    if(terminalCredsLoadBtn){ terminalCredsLoadBtn.addEventListener("click", function(){ terminalCredsLoad(true); }); }
    var terminalCredsClearAllBtn = $("#terminalCredsClearAllBtn");
    if(terminalCredsClearAllBtn){ terminalCredsClearAllBtn.addEventListener("click", terminalCredsClearAll); }
    var m10_11ResilienceRefreshBtn = $("#m10_11ResilienceRefreshBtn");
  if(m10_11ResilienceRefreshBtn){ m10_11ResilienceRefreshBtn.addEventListener("click", function(){ m10_11LoadResilience(m10_11ResilienceKeyed); }); }
  var m10_11ResilienceLoadBtn = $("#m10_11ResilienceLoadBtn");
  if(m10_11ResilienceLoadBtn){ m10_11ResilienceLoadBtn.addEventListener("click", function(){ m10_11LoadResilience(true); }); }
  var m10_11ResilienceCooldownBtn = $("#m10_11ResilienceCooldownBtn");
  if(m10_11ResilienceCooldownBtn){ m10_11ResilienceCooldownBtn.addEventListener("click", function(){ go("cooldown"); }); }

  /* ---------- Resilience B6 writes (M10-11b) ----------
     Breaker reset, settings PATCH and per-model cooldown set/clear:
     all TierManagement / admin scope, all through the shared
     adminHeaders() helper — never a second auth path. Every
     success/failure is shown from the live response: the error body
     is OpenAI-shaped (error.message), parsed by m10_11bErrText, and
     the write responses carry the fresh settings feed, so the
     settings card re-renders from the response itself — no second
     fetch, no invented result. */
  function m10_11bStatus(id, msg, isErr){
    var el = $(id); if(!el) return;
    if(msg){ el.style.display = ""; el.textContent = msg; el.style.color = isErr ? "var(--red)" : ""; }
    else { el.style.display = "none"; el.textContent = ""; }
  }
  /* B6 nit-fix: disable a write button while its request is in
     flight, re-enable it on both the success and the failure path.
     Reset buttons stay disabled when the settings feed says this
     engine cannot reset — a failed reset must not re-enable a
     button the feed disabled. */
  function m10_11bSetWriteBusy(btn, busy, isReset){
    if(!btn) return;
    if(busy){ btn.disabled = true; return; }
    if(isReset && m10_11bResetSupported === false) return;
    btn.disabled = false;
  }
  function m10_11bErrText(r, fallback){
    return r.text().then(function(t){
      var msg = fallback;
      try{
        var d = JSON.parse(t);
        if(d && d.error){ msg = (typeof d.error === "string") ? d.error : (d.error.message || msg); }
      }catch(e){ if(t) msg = t; }
      return msg;
    });
  }
  function m10_11bRenderSettings(d){
    d = d || {};
    var sel = $("#m10_11bSettingsModeSel");
    if(sel) sel.value = d.cooldown_mode || "";
    var persisted = $("#m10_11bSettingsPersisted");
    if(persisted) persisted.textContent = d.persisted ? "Settings loaded — changes are saved to the routing config and survive a restart." : "Settings loaded — no persist function is wired, so a mode change applies now but does not survive a restart.";
    var unsup = $("#m10_11bSettingsUnsupported");
    if(unsup){
      /* A9.4 §12 decision: settings with no runtime backing stay unbuilt and
         are never presented as controls here. The feed's unsupported list is
         read only to know that something is unbacked — the fields are never
         named as if a control existed, because none does. */
      var list = Array.isArray(d.unsupported) ? d.unsupported : [];
      unsup.textContent = "Decision: resilience settings with no runtime backing stay unbuilt and are not offered as controls in this view — the engine reads those values when it is built and exposes no runtime setter, so change them in the config file and restart. Only settings the backend genuinely applies and persists are editable here.";
    }
    m10_11bResetSupported = (d.reset_supported === true);
    var note = $("#m10_11bResetNote");
    if(note) note.textContent = d.reset_supported ? "Breaker reset is supported by this engine." : "Breaker reset is not available on this engine — it exposes no breaker-reset method (reset answers 501).";
    var allBtn = $("#m10_11bResetAllBtn");
    if(allBtn) allBtn.disabled = !d.reset_supported;
    if(!d.reset_supported){
      $$("#m10_11ResilienceBreakersBody button").forEach(function(btn){ btn.disabled = true; btn.title = "Breaker reset is not available on this engine"; });
    }
    /* Overrides only: chains whose mode is set. A chain with no
       override inherits the global mode and is not listed. */
    var chains = Array.isArray(d.chains) ? d.chains.filter(function(c){ return c && c.mode; }) : [];
    var cbody = $("#m10_11bCooldownChainsBody");
    if(cbody){
      cbody.innerHTML = "";
      chains.forEach(function(c){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(c.model || "—") + '</td>' +
          '<td style="font-size:12.5px">' + escHtml(c.mode || "—") + '</td>' +
          '<td style="font-size:12.5px">' + escHtml(c.effective_mode || c.mode || "—") + '</td>';
        var td = document.createElement("td");
        var clearBtn = document.createElement("button");
        clearBtn.type = "button";
        clearBtn.className = "btn small";
        clearBtn.textContent = "Clear";
        clearBtn.addEventListener("click", function(){ m10_11bClearCooldown(c.model, clearBtn); });
        td.appendChild(clearBtn);
        tr.appendChild(td);
        cbody.appendChild(tr);
      });
    }
    var cempty = $("#m10_11bCooldownChainsEmpty");
    if(cempty) cempty.style.display = chains.length === 0 ? "block" : "none";
    m10_11bSettingsLoaded = true;
  }
  function m10_11bLoadSettingsWith(headers){
    var opts = headers ? {headers: headers} : undefined;
    return fetch("/api/resilience/settings", opts).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Could not load settings (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      m10_11bRenderSettings(d || {});
      m10_11bStatus("#m10_11bSettingsStatus", null);
    }).catch(function(err){
      m10_11bStatus("#m10_11bSettingsStatus", err.message, true);
    });
  }
  function m10_11bLoadSettings(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return;
    }
    m10_11bLoadSettingsWith(headers);
  }
  function m10_11bResetBreaker(provider, btn){
    if(!provider) return;
    if(!window.confirm("Reset the circuit breaker for " + provider + "? Its counted failures and open window are cleared, so it is tried again at once.")) return;
    var headers = adminHeaders(); if(!headers) return;
    m10_11bSetWriteBusy(btn, true, true);
    fetch("/api/resilience/breakers/reset", {method: "POST", headers: headers, body: JSON.stringify(m10_11bResetRequestBody(provider, false))}).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Reset failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      var names = (d && Array.isArray(d.reset)) ? d.reset.join(", ") : provider;
      m10_11bStatus("#m10_11bResetStatus", "Breaker reset: " + names + " (" + ((d && d.reset_count) || 0) + " reset).");
      toast("Breaker for " + provider + " reset");
      m10_11bSetWriteBusy(btn, false, true);
      /* The keyed write succeeded, so the key is good: the
         breaker-table reload below must go out keyed too, even
         if the operator never key-loaded the view first. */
      m10_11ResilienceKeyed = true;
      m10_11LoadResilience(m10_11ResilienceKeyed);
    }).catch(function(err){ m10_11bSetWriteBusy(btn, false, true); m10_11bStatus("#m10_11bResetStatus", err.message, true); });
  }
  function m10_11bResetAllBreakers(){
    if(!window.confirm("Reset all circuit breakers? Every provider's counted failures and open window are cleared.")) return;
    var headers = adminHeaders(); if(!headers) return;
    var btn = $("#m10_11bResetAllBtn");
    m10_11bSetWriteBusy(btn, true, true);
    fetch("/api/resilience/breakers/reset", {method: "POST", headers: headers, body: JSON.stringify(m10_11bResetRequestBody(null, true))}).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Reset-all failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      var names = (d && Array.isArray(d.reset)) ? d.reset.join(", ") : "";
      m10_11bStatus("#m10_11bResetStatus", "Breakers reset: " + ((d && d.reset_count) || 0) + (names ? " — " + names : "") + ".");
      toast("All breakers reset");
      m10_11bSetWriteBusy(btn, false, true);
      m10_11ResilienceKeyed = true;
      m10_11LoadResilience(m10_11ResilienceKeyed);
    }).catch(function(err){ m10_11bSetWriteBusy(btn, false, true); m10_11bStatus("#m10_11bResetStatus", err.message, true); });
  }
  function m10_11bSaveSettings(){
    var sel = $("#m10_11bSettingsModeSel");
    var mode = sel ? sel.value : "";
    var headers = adminHeaders(); if(!headers) return;
    var btn = $("#m10_11bSettingsSaveBtn");
    m10_11bSetWriteBusy(btn, true, false);
    fetch("/api/resilience/settings", {method: "PATCH", headers: headers, body: JSON.stringify(m10_11bSettingsPatchBody(mode))}).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Save failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      m10_11bRenderSettings(d || {});
      m10_11bStatus("#m10_11bSettingsStatus", "Cooldown mode saved: " + ((d && d.cooldown_mode) || mode || "inherited default") + ".");
      toast("Resilience settings saved");
      m10_11bSetWriteBusy(btn, false, false);
      m10_11ResilienceKeyed = true;
      m10_11LoadResilience(m10_11ResilienceKeyed);
    }).catch(function(err){ m10_11bSetWriteBusy(btn, false, false); m10_11bStatus("#m10_11bSettingsStatus", err.message, true); });
  }
  function m10_11bSetCooldown(){
    var modelEl = $("#m10_11bCooldownModelInput");
    var modeEl = $("#m10_11bCooldownModeSel");
    var model = modelEl ? modelEl.value.trim() : "";
    var mode = modeEl ? modeEl.value : "";
    if(!model){ m10_11bStatus("#m10_11bCooldownStatus", "Type a model id first, e.g. openai/gpt-5.", true); return; }
    if(!mode){ m10_11bStatus("#m10_11bCooldownStatus", "Pick a cooldown mode first.", true); return; }
    var headers = adminHeaders(); if(!headers) return;
    var btn = $("#m10_11bCooldownSetBtn");
    m10_11bSetWriteBusy(btn, true, false);
    fetch("/api/resilience/cooldowns", {method: "POST", headers: headers, body: JSON.stringify({model: model, mode: mode})}).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Set failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      m10_11bRenderSettings(d || {});
      m10_11bStatus("#m10_11bCooldownStatus", "Cooldown override set: " + model + " → " + mode + ".");
      toast("Cooldown override set for " + model);
      m10_11bSetWriteBusy(btn, false, false);
      m10_11ResilienceKeyed = true;
      m10_11LoadResilience(m10_11ResilienceKeyed);
    }).catch(function(err){ m10_11bSetWriteBusy(btn, false, false); m10_11bStatus("#m10_11bCooldownStatus", err.message, true); });
  }
  function m10_11bClearCooldown(model, btn){
    model = (model || "").trim();
    if(!model){
      var modelEl = $("#m10_11bCooldownModelInput");
      model = modelEl ? modelEl.value.trim() : "";
    }
    if(!model){ m10_11bStatus("#m10_11bCooldownStatus", "Type a model id first, e.g. openai/gpt-5.", true); return; }
    if(!window.confirm("Clear the cooldown override for " + model + "? It will inherit the global cooldown mode again.")) return;
    var headers = adminHeaders(); if(!headers) return;
    if(!btn) btn = $("#m10_11bCooldownClearBtn");
    m10_11bSetWriteBusy(btn, true, false);
    fetch(m10_11bCooldownPath(model), {method: "DELETE", headers: headers}).then(function(r){
      if(!r.ok) return m10_11bErrText(r, "Clear failed (HTTP " + r.status + ")").then(function(m){ throw new Error(m); });
      return r.json();
    }).then(function(d){
      m10_11bRenderSettings(d || {});
      m10_11bStatus("#m10_11bCooldownStatus", "Cooldown override cleared for " + model + " — it inherits the global mode again.");
      toast("Cooldown override cleared for " + model);
      m10_11bSetWriteBusy(btn, false, false);
      m10_11ResilienceKeyed = true;
      m10_11LoadResilience(m10_11ResilienceKeyed);
    }).catch(function(err){ m10_11bSetWriteBusy(btn, false, false); m10_11bStatus("#m10_11bCooldownStatus", err.message, true); });
  }
  var m10_11bResetAllBtn = $("#m10_11bResetAllBtn");
  if(m10_11bResetAllBtn){ m10_11bResetAllBtn.addEventListener("click", m10_11bResetAllBreakers); }
  var m10_11bSettingsSaveBtn = $("#m10_11bSettingsSaveBtn");
  if(m10_11bSettingsSaveBtn){ m10_11bSettingsSaveBtn.addEventListener("click", m10_11bSaveSettings); }
  var m10_11bSettingsLoadBtn = $("#m10_11bSettingsLoadBtn");
  if(m10_11bSettingsLoadBtn){ m10_11bSettingsLoadBtn.addEventListener("click", function(){ m10_11bLoadSettings(true); }); }
  var m10_11bCooldownSetBtn = $("#m10_11bCooldownSetBtn");
  if(m10_11bCooldownSetBtn){ m10_11bCooldownSetBtn.addEventListener("click", m10_11bSetCooldown); }
  var m10_11bCooldownClearBtn = $("#m10_11bCooldownClearBtn");
  if(m10_11bCooldownClearBtn){ m10_11bCooldownClearBtn.addEventListener("click", function(){ m10_11bClearCooldown("", m10_11bCooldownClearBtn); }); }
  var m10_11HealthRefreshBtn = $("#m10_11HealthRefreshBtn");
  if(m10_11HealthRefreshBtn){ m10_11HealthRefreshBtn.addEventListener("click", m10_11LoadHealth); }
  /* Refresh while either section is open, so a breaker trip or a
     burst of traffic shows up without reopening the page. The
     Resilience refresh reuses the keyed state: without a key it
     stays on the needs-key card, it never toasts for a key. */
  setInterval(function(){
    var v = $("#view-resilience");
    if(v && v.classList.contains("on")) m10_11LoadResilience(m10_11ResilienceKeyed);
    var h = $("#view-health");
    if(h && h.classList.contains("on")) m10_11LoadHealth();
  }, 5000);


  /* ---------- Analytics page (M10-15) ----------
     Four feeds only, all read for the same ?window= value:
     GET /api/analytics/summary, /by-provider, /by-model, /costs
     (server.go:1444-1447, guard.go:183-186, Tier Management +
     admin scope). Those four feeds are the whole scope of this
     page: no further breakdown and no health table is built,
     because no backend feed provides them — the absence is the
     design, not an empty state. At 0 traffic every value reads
     "No data yet", never a zero dressed up as a measurement.
     Auth follows the shared pattern: the first load tries without
     a key (works when auth is relaxed); a 401/403 shows the honest
     key card, and Load analytics re-fetches all four feeds through
     adminHeaders() — the key is typed fresh, read once, never
     stored. */
  /* M10-15-PURE-START */
  function m10_15FmtUSD(v){ return "$" + Number(v || 0).toFixed(2); }
  function m10_15FmtInt(n){ return Number(n || 0).toLocaleString("en-US"); }
  function m10_15CostLabel(status){
    if(status === "complete") return "all rows priced";
    if(status === "priced_only") return "priced rows only";
    if(status === "no_data") return "no data yet";
    return "unknown";
  }
  /* Summary KPIs straight from GET /api/analytics/summary. A
     window with no rows returns nulls, so the render shows "No
     data yet" — never a 0 that would imply measured zeros. */
  function m10_15SummaryKpis(d){
    d = d || {};
    if(!d.has_data) return {requests: null, ok: null, errors: null, totalTokens: null, meanLatencyMs: null, pricedCost: null, costStatus: (d.cost_status || "no_data"), costLabel: m10_15CostLabel(d.cost_status || "no_data"), errorRate: null, note: "No data yet — no usage rows in this window."};
    var req = Number(d.requests || 0);
    return {requests: req, ok: Number(d.ok || 0), errors: Number(d.errors || 0), totalTokens: Number(d.total_tokens || 0), meanLatencyMs: Number(d.mean_latency_ms || 0), pricedCost: Number(d.priced_cost_usd || 0), costStatus: (d.cost_status || "unknown"), costLabel: m10_15CostLabel(d.cost_status), errorRate: (req > 0 ? (Number(d.errors || 0) / req) * 100 : null), note: (d.note || "")};
  }
  /* Provider rows straight from GET /api/analytics/by-provider,
     most requests first. A provider with no rows simply does not
     appear — never a zero-filled row. */
  function m10_15ProviderRows(d){
    var rows = ((d || {}).providers || []).map(function(p){
      return {provider: p.provider, requests: Number(p.requests || 0), ok: Number(p.ok || 0), errors: Number(p.errors || 0), totalTokens: Number(p.total_tokens || 0), pricedCost: Number(p.priced_cost_usd || 0), unpricedRequests: Number(p.unpriced_requests || 0), unpricedKnown: !!p.unpriced_requests_known};
    });
    rows.sort(function(a, b){ return b.requests - a.requests; });
    return rows;
  }
  /* Model rows straight from GET /api/analytics/by-model, most
     requests first. */
  function m10_15ModelRows(d){
    var rows = ((d || {}).models || []).map(function(m){
      return {model: m.model, provider: m.provider, requests: Number(m.requests || 0), totalTokens: Number(m.total_tokens || 0), pricedCost: Number(m.priced_cost_usd || 0), unpricedRequests: Number(m.unpriced_requests || 0), unpricedKnown: !!m.unpriced_requests_known};
    });
    rows.sort(function(a, b){ return b.requests - a.requests; });
    return rows;
  }
  /* Cost figures straight from GET /api/analytics/costs. There is
     deliberately no total-cost field: with unpriced rows present
     the true total is unknown. */
  function m10_15CostsKpis(d){
    d = d || {};
    if(!d.has_data) return {requests: null, pricedCost: null, unpricedRequests: null, unpricedTokens: null, costStatus: (d.cost_status || "no_data"), costLabel: m10_15CostLabel(d.cost_status || "no_data"), note: "No data yet — no usage rows in this window."};
    return {requests: Number(d.requests || 0), pricedCost: Number(d.priced_cost_usd || 0), unpricedRequests: (d.unpriced_requests == null ? null : Number(d.unpriced_requests)), unpricedTokens: (d.unpriced_tokens == null ? null : Number(d.unpriced_tokens)), costStatus: (d.cost_status || "unknown"), costLabel: m10_15CostLabel(d.cost_status), note: (d.note || "")};
  }
  /* M10-15-PURE-END */
  var m10_15Keyed = false; /* the last successful load sent an admin key */
  function m10_15WindowValue(){ var s = $("#m10_15WindowSel"); return s ? s.value : "day"; }
  function m10_15SetText(id, text){ var el = $(id); if(el) el.textContent = text; }
  function m10_15ShowKeyCard(show){ var c = $("#m10_15KeyCard"); if(c) c.style.display = show ? "" : "none"; }
  function m10_15ShowError(msg){ var c = $("#m10_15ErrorCard"); var e = $("#m10_15Error"); if(e) e.textContent = msg || ""; if(c) c.style.display = msg ? "" : "none"; }
  function m10_15RenderAnalytics(summary, byProv, byModel, costs){
    var k = m10_15SummaryKpis(summary);
    var noData = "No data yet";
    m10_15SetText("#m10_15KpiRequests", k.requests == null ? noData : m10_15FmtInt(k.requests));
    m10_15SetText("#m10_15KpiTokens", k.totalTokens == null ? noData : m10_15FmtInt(k.totalTokens));
    m10_15SetText("#m10_15KpiLatency", k.meanLatencyMs == null ? noData : k.meanLatencyMs.toFixed(1) + " ms");
    m10_15SetText("#m10_15KpiSpend", k.pricedCost == null ? noData : m10_15FmtUSD(k.pricedCost));
    m10_15SetText("#m10_15KpiErrRate", k.errorRate == null ? noData : k.errorRate.toFixed(1) + "%");
    m10_15SetText("#m10_15KpiCostStatus", k.costLabel);
    m10_15SetText("#m10_15KpiCostNote", k.note);
    m10_15SetText("#m10_15SummaryNote", k.note);
    var prows = m10_15ProviderRows(byProv);
    var pbody = $("#m10_15ProviderBody");
    if(pbody){
      pbody.innerHTML = "";
      prows.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          "<td>" + escHtml(row.provider) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.requests) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.ok) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.errors) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.totalTokens) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtUSD(row.pricedCost) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + (row.unpricedKnown ? m10_15FmtInt(row.unpricedRequests) : "—") + "</td>";
        pbody.appendChild(tr);
      });
    }
    var pempty = $("#m10_15ProviderEmpty");
    if(pempty) pempty.style.display = prows.length === 0 ? "" : "none";
    m10_15SetText("#m10_15ProviderMeta", prows.length === 0 ? "No data yet" : m10_15FmtInt(prows.length) + " provider" + (prows.length === 1 ? "" : "s"));
    var mrows = m10_15ModelRows(byModel);
    var mbody = $("#m10_15ModelBody");
    if(mbody){
      mbody.innerHTML = "";
      mrows.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          "<td>" + escHtml(row.model) + "</td>" +
          "<td>" + escHtml(row.provider) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.requests) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtInt(row.totalTokens) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + m10_15FmtUSD(row.pricedCost) + "</td>" +
          '<td class="num mono" style="font-size:12.5px">' + (row.unpricedKnown ? m10_15FmtInt(row.unpricedRequests) : "—") + "</td>";
        mbody.appendChild(tr);
      });
    }
    var mempty = $("#m10_15ModelEmpty");
    if(mempty) mempty.style.display = mrows.length === 0 ? "" : "none";
    m10_15SetText("#m10_15ModelMeta", mrows.length === 0 ? "No data yet" : m10_15FmtInt(mrows.length) + " model" + (mrows.length === 1 ? "" : "s"));
    var c = m10_15CostsKpis(costs);
    m10_15SetText("#m10_15CostsSpend", c.pricedCost == null ? noData : m10_15FmtUSD(c.pricedCost));
    m10_15SetText("#m10_15CostsUnpricedReq", c.unpricedRequests == null ? "—" : m10_15FmtInt(c.unpricedRequests));
    m10_15SetText("#m10_15CostsUnpricedTok", c.unpricedTokens == null ? "—" : m10_15FmtInt(c.unpricedTokens));
    m10_15SetText("#m10_15CostsStatus", c.costLabel);
    m10_15SetText("#m10_15CostsNote", c.note);
    /* The "Live" pills stay hidden until this first successful
       load populates the cards: before any feed has answered the
       values are still "—" / "Loading live data…", so claiming
       live data would be false. Render runs only on a successful
       load of all four feeds, so revealing here is honest. */
    $$(".m10_15LivePill").forEach(function(p){ p.style.display = ""; });
    m10_15ShowError("");
  }
  function m10_15LoadAnalytics(useKey){
    var win = m10_15WindowValue();
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return;
    }
    var opts = headers ? {headers: headers} : {};
    var urls = ["/api/analytics/summary?window=" + win, "/api/analytics/by-provider?window=" + win, "/api/analytics/by-model?window=" + win, "/api/analytics/costs?window=" + win];
    Promise.all(urls.map(function(u){
      return fetch(u, opts).then(function(r){
        if(r.status === 401 || r.status === 403){ var e = new Error("needs-key"); e.needsKey = true; throw e; }
        if(!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      });
    })).then(function(parts){
      m10_15Keyed = !!useKey;
      m10_15ShowKeyCard(false);
      m10_15RenderAnalytics(parts[0], parts[1], parts[2], parts[3]);
    }).catch(function(err){
      if(err && err.needsKey){ m10_15ShowKeyCard(true); m10_15ShowError(""); return; }
      m10_15ShowError("Could not load analytics — the feed did not answer. Values above are stale or empty, not measured.");
    });
  }
  var m10_15RefreshBtn = $("#m10_15RefreshBtn");
  if(m10_15RefreshBtn){ m10_15RefreshBtn.addEventListener("click", function(){ m10_15LoadAnalytics(m10_15Keyed); }); }
  var m10_15LoadBtn = $("#m10_15LoadBtn");
  if(m10_15LoadBtn){ m10_15LoadBtn.addEventListener("click", function(){ m10_15LoadAnalytics(true); }); }
  var m10_15WindowSel = $("#m10_15WindowSel");
  if(m10_15WindowSel){ m10_15WindowSel.addEventListener("change", function(){ m10_15LoadAnalytics(m10_15Keyed); }); }

  /* ---------- Batch + Responses (M10-16) ----------
     Batch: read-only job list from GET /v1/batches (server.go
     batches block :1571-1577, guard.go:329 — gateway key, chat
     scope, the list is per-key). Create/cancel are NOT wired in
     M10: creating a batch spends quota through a gateway-key
     API and the operator-key flow for it is undecided, so this
     section has no create/cancel buttons at all — not disabled
     ones, none. First load tries without a key; a 401/403 shows
     the honest needs-key state, and Load batches re-sends with
     the key typed fresh in the sidebar (adminHeaders, the same
     helper as Combos). Batch is not interval-refreshed: the key
     is never stored, so a silent refresh would 401 or demand
     the key again — it refreshes on open and on Refresh only.
     Responses: identifiers, model, status, continuation chain
     and counts only, from GET /dashboard/responses and
     GET /dashboard/responses/tree (server.go:1591-1592,
     auth-exempt). No prompt or response text is ever read or
     rendered: the pure helpers below copy only id, model,
     status, previous_response_id, provider, created_at, stream
     and session_tokens. Conversations are CUT (plan §5 M10-16):
     the sector-typical Conversations is chat history we do not store;
     Responses is our equivalent, labelled as such in the
     section heading. */
  /* M10-16-START */
  var m10_16BatchKeyed = false;
  var m10_16BatchState = "idle";
  var m10_16BatchList = [];
  /* M10-16-PURE-START */
  function m10_16BatchRows(d){
    var list = (d && Array.isArray(d.data)) ? d.data : [];
    return list.map(function(b){
      var c = b.request_counts || {};
      return {id: b.id || "", status: b.status || "", model: (b.model == null ? null : b.model),
        completed: Number(c.completed || 0), failed: Number(c.failed || 0), total: Number(c.total || 0),
        createdAt: Number(b.created_at || 0)};
    });
  }
  function m10_16BatchPill(status){
    if(status === "completed") return "up";
    if(status === "failed") return "down";
    return "flat";
  }
  function m10_16ResponsesRows(d){
    var list = (d && Array.isArray(d.responses)) ? d.responses : [];
    return list.map(function(r){
      return {id: r.id || "", model: r.model || "", status: r.status || "",
        previousId: r.previous_response_id || "", provider: r.provider || "",
        createdAt: Number(r.created_at || 0), sessionTokens: Number(r.session_tokens || 0),
        stream: !!r.stream};
    });
  }
  function m10_16ResponsesTreeRows(feed){
    var rows = [];
    function walk(nodes, depth){
      (nodes || []).forEach(function(n){
        rows.push({id: n.id || "", model: n.model || "", status: n.status || "",
          provider: n.provider || "", depth: depth, parentMissing: !!n.parent_missing});
        walk(n.children, depth + 1);
      });
    }
    walk(feed && feed.roots, 0);
    return rows;
  }
  function m10_16FmtTime(ts){
    if(!ts) return "—";
    var d = new Date(Number(ts) * 1000);
    if(isNaN(d.getTime())) return "—";
    return d.toISOString().replace("T", " ").replace(/\.\d+Z$/, "Z");
  }
  /* M10-16-PURE-END */
  function m10_16RenderBatch(){
    var count = $("#batchPageCount");
    if(count) count.textContent = m10_16BatchState === "live" ? fmtNum(m10_16BatchList.length) + " batches" : (m10_16BatchState === "loading" ? "Loading live data…" : "—");
    var body = $("#batchPageBody");
    if(body){
      body.innerHTML = "";
      m10_16BatchList.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.id) + '</td>' +
          '<td><span class="pill ' + m10_16BatchPill(row.status) + '">' + escHtml(row.status) + '</span></td>' +
          '<td class="mono" style="font-size:12.5px">' + (row.model == null ? "—" : escHtml(row.model)) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.completed) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.failed) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.total) + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(m10_16FmtTime(row.createdAt)) + '</td>';
        body.appendChild(tr);
      });
    }
    var empty = $("#batchPageEmpty");
    if(empty) empty.style.display = (m10_16BatchState === "live" && m10_16BatchList.length === 0) ? "block" : "none";
    var key = $("#batchPageKey");
    if(key) key.style.display = (m10_16BatchState === "needs-key") ? "block" : "none";
    var err = $("#batchPageError");
    if(err){
      if(m10_16BatchState === "unavailable"){ err.style.display = "block"; err.textContent = "Could not load batches — the feed did not answer. The list above is stale or empty, not measured."; }
      else { err.style.display = "none"; }
    }
  }
  function m10_16LoadBatch(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return;
    }
    m10_16BatchState = "loading";
    m10_16RenderBatch();
    var opts = headers ? {headers: headers} : undefined;
    fetch("/v1/batches?limit=100", opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("HTTP " + r.status); e.auth = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      m10_16BatchState = "live";
      m10_16BatchKeyed = !!useKey;
      m10_16BatchList = m10_16BatchRows(d);
      m10_16RenderBatch();
    }).catch(function(err){
      m10_16BatchState = err && err.auth ? "needs-key" : "unavailable";
      m10_16RenderBatch();
    });
  }
  function m10_16RenderResponses(d){
    var stored = $("#responsesPageStored"); if(stored) stored.textContent = fmtNum(d.stored);
    var created = $("#responsesPageCreated"); if(created) created.textContent = fmtNum(d.created);
    var cont = $("#responsesPageContinuations"); if(cont) cont.textContent = fmtNum(d.continuations);
    var rows = m10_16ResponsesRows(d);
    var count = $("#responsesPageCount");
    if(count) count.textContent = fmtNum(rows.length) + " responses";
    var body = $("#responsesPageBody");
    if(body){
      body.innerHTML = "";
      rows.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.id) + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.model) + '</td>' +
          '<td><span class="pill ' + (row.status === "completed" ? "up" : (row.status === "failed" ? "down" : "flat")) + '">' + escHtml(row.status) + '</span></td>' +
          '<td class="mono" style="font-size:12.5px">' + (row.previousId ? escHtml(row.previousId) : "— root") + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + (row.provider ? escHtml(row.provider) : "—") + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(m10_16FmtTime(row.createdAt)) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.sessionTokens) + '</td>' +
          '<td>' + (row.stream ? "yes" : "no") + '</td>';
        body.appendChild(tr);
      });
    }
    var empty = $("#responsesPageEmpty");
    if(empty) empty.style.display = (rows.length === 0) ? "block" : "none";
    var meta = $("#responsesPageMeta");
    if(meta) meta.textContent = "Stored " + fmtNum(d.stored) + " · created " + fmtNum(d.created) + " · continuations " + fmtNum(d.continuations) + " · evicted " + fmtNum(d.evicted) + " · restored " + fmtNum(d.restored) + ".";
  }
  function m10_16RenderResponsesTree(d){
    var meta = $("#responsesPageTreeMeta");
    if(meta) meta.textContent = fmtNum(d.total) + " nodes · " + fmtNum(d.branched) + " branched";
    var rows = m10_16ResponsesTreeRows(d);
    var tree = $("#responsesPageTree");
    if(tree){
      tree.innerHTML = "";
      rows.forEach(function(row){
        var div = document.createElement("div");
        div.style.cssText = "font-size:12.5px; padding:6px 0 6px " + (row.depth * 18) + "px; border-bottom:1px solid var(--ring)";
        div.innerHTML = '<span class="mono">' + escHtml(row.id) + '</span> <span style="color:var(--text-2)">· ' + escHtml(row.model) + ' · ' + escHtml(row.status) + '</span>' + (row.parentMissing ? ' <span class="pill down">parent missing</span>' : '');
        tree.appendChild(div);
      });
    }
    var empty = $("#responsesPageTreeEmpty");
    if(empty) empty.style.display = (rows.length === 0) ? "block" : "none";
  }
  function m10_16LoadResponses(){
    fetch("/dashboard/responses").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      m10_16RenderResponses(d);
      var err = $("#responsesPageError"); if(err) err.style.display = "none";
    }).catch(function(){
      var err = $("#responsesPageError");
      if(err){ err.style.display = "block"; err.textContent = "Could not load responses — the feed did not answer. The table above is stale or empty, not measured."; }
    });
    fetch("/dashboard/responses/tree").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      m10_16RenderResponsesTree(d);
      var err = $("#responsesPageTreeError"); if(err) err.style.display = "none";
    }).catch(function(){
      var err = $("#responsesPageTreeError");
      if(err){ err.style.display = "block"; err.textContent = "Could not load the chain tree — the feed did not answer."; }
    });
  }
  var batchPageRefreshBtn = $("#batchPageRefreshBtn");
  if(batchPageRefreshBtn){ batchPageRefreshBtn.addEventListener("click", function(){ m10_16LoadBatch(m10_16BatchKeyed); }); }
  var batchPageLoadBtn = $("#batchPageLoadBtn");
  if(batchPageLoadBtn){ batchPageLoadBtn.addEventListener("click", function(){ m10_16LoadBatch(true); }); }
  var responsesPageRefreshBtn = $("#responsesPageRefreshBtn");
  if(responsesPageRefreshBtn){ responsesPageRefreshBtn.addEventListener("click", m10_16LoadResponses); }
  /* Refresh the Responses section while it is open (both feeds are
     auth-exempt, so a silent refresh is safe). Batch is not
     refreshed here — its key is never stored, so a silent refresh
     would 401 or demand the key again; it refreshes on open and
     on Refresh instead. */
  setInterval(function(){
    var r = $("#view-responses");
    if(r && r.classList.contains("on")) m10_16LoadResponses();
  }, 5000);
  /* M10-16-END */

  /* ---------- M10-9 Audit: guard denials, key lifecycle,
     management actions, MCP audit (read-only) ----------
     Live against GET /dashboard/audit (server.go:1393,
     guard.go:115 — Tier Management, admin scope). The feed has
     four categories, and the page renders exactly what each one
     provides, nothing more:
       guard_denials — LIVE COUNTERS ONLY (total, loopback
         refusals, guardrail-blocked prompts, security refusals
         by label). No per-event denial log exists, so the feed's
         entries list is always empty and this page shows the
         counts + the feed's own note, never reconstructed rows.
       key_lifecycle / management_posts — NO STRUCTURED SOURCE
         YET (available false, total 0, entries []). The page
         shows the honest empty state + the feed's note, and
         never invents a row for a real disable/revoke/rotate
         or a real admin POST.
       mcp_audit — REAL per-event rows (tool, caller kind/id,
         decision, reason, input hash, error code), newest
         first, paginated by limit/offset (default 50). The
         pure helper copies only those fields: output summaries
         are dropped by the feed and never reach this page.
     There is NO actor/action filter in the feed and no
     pagination for the three non-MCP categories, so this page
     has no filter controls — the note under the MCP table says
     so. Read-only: no audit mutation controls exist.
     Auth: first load tries without a key; a 401/403 shows the
     needs-key card and Load audit re-sends with the key typed
     fresh in the sidebar (adminHeaders). The key is never
     stored, so there is no silent refresh — open + Refresh +
     Older/Newer only. */
  /* M10-9-START */
  var m10_9Keyed = false; /* the last successful load sent an admin key */
  var m10_9Offset = 0;
  var m10_9Limit = 50;
  var m10_9Total = 0;
  /* M10-9-PURE-START */
  function m10_9FmtTime(ts){
    if(!ts) return "—";
    var d = new Date(ts);
    if(isNaN(d.getTime())) return "—";
    return d.toISOString().replace("T", " ").replace(/\.\d+Z$/, " UTC");
  }
  function m10_9McpRows(d){
    var cat = (d && d.mcp_audit) || {};
    var list = Array.isArray(cat.entries) ? cat.entries : [];
    return list.map(function(e){
      return {timestamp: e.timestamp || "", tool: e.tool || "",
        callerKind: e.caller_kind || "", callerId: e.caller_id || "",
        decision: e.decision || "", reason: e.reason || "",
        inputHash: e.input_hash || "",
        errorCode: (e.error_code == null ? 0 : Number(e.error_code))};
    });
  }
  function m10_9DenialRows(d){
    var cat = (d && d.guard_denials) || {};
    var map = cat.security_refusals || {};
    var rows = Object.keys(map).map(function(k){
      return {label: k, count: Number(map[k] || 0)};
    });
    rows.sort(function(a, b){
      if(b.count !== a.count) return b.count - a.count;
      return a.label < b.label ? -1 : (a.label > b.label ? 1 : 0);
    });
    return rows;
  }
  function m10_9McpPageLabel(total, offset, shown){
    if(!total) return "No entries";
    var first = offset + 1;
    var last = offset + shown;
    if(last > total) last = total;
    return "Showing " + first + "–" + last + " of " + total;
  }
  /* M10-9-PURE-END */
  function m10_9SetText(id, text){ var el = $(id); if(el) el.textContent = text; }
  function m10_9ShowKeyCard(show){ var c = $("#m10_9KeyCard"); if(c) c.style.display = show ? "" : "none"; }
  function m10_9ShowError(msg){ var c = $("#m10_9ErrorCard"); var e = $("#m10_9Error"); if(e) e.textContent = msg || ""; if(c) c.style.display = msg ? "" : "none"; }
  function m10_9RenderAudit(d){
    var den = d.guard_denials || {};
    m10_9SetText("#m10_9DenialsTotal", (den.total == null ? "—" : fmtNum(den.total) + " denials"));
    m10_9SetText("#m10_9DenialsTotalNum", den.total == null ? "—" : fmtNum(den.total));
    m10_9SetText("#m10_9LocalOnly", den.local_only_denials == null ? "—" : fmtNum(den.local_only_denials));
    m10_9SetText("#m10_9GuardrailBlocked", den.guardrail_blocked == null ? "—" : fmtNum(den.guardrail_blocked));
    m10_9SetText("#m10_9SecRefTotal", den.security_refusals_total == null ? "—" : fmtNum(den.security_refusals_total));
    m10_9SetText("#m10_9DenialsNote", den.note || "");
    var srows = m10_9DenialRows(d);
    var sbody = $("#m10_9SecRefBody");
    if(sbody){
      sbody.innerHTML = "";
      srows.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.label) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(row.count) + "</td>";
        sbody.appendChild(tr);
      });
    }
    var sempty = $("#m10_9SecRefEmpty");
    if(sempty) sempty.style.display = srows.length === 0 ? "" : "none";
    var key = d.key_lifecycle || {};
    m10_9SetText("#m10_9KeyStatus", key.available ? fmtNum(key.total || 0) + " events" : "Not available");
    m10_9SetText("#m10_9KeyNote", key.note || "");
    var kempty = $("#m10_9KeyEmpty");
    if(kempty) kempty.style.display = (key.entries && key.entries.length) ? "none" : "";
    var mgmt = d.management_posts || {};
    m10_9SetText("#m10_9MgmtStatus", mgmt.available ? fmtNum(mgmt.total || 0) + " actions" : "Not available");
    m10_9SetText("#m10_9MgmtNote", mgmt.note || "");
    var mempty = $("#m10_9MgmtEmpty");
    if(mempty) mempty.style.display = (mgmt.entries && mgmt.entries.length) ? "none" : "";
    var mcp = d.mcp_audit || {};
    var mrows = m10_9McpRows(d);
    m10_9Total = (mcp.total == null ? 0 : Number(mcp.total));
    m10_9SetText("#m10_9McpCount", mcp.available ? fmtNum(m10_9Total) + " entries" : "No audit log wired");
    m10_9SetText("#m10_9McpNote", mcp.note || "");
    m10_9SetText("#m10_9McpMeta", mcp.available ? ("Cap " + fmtNum(mcp.cap || 0) + " entries · " + fmtNum(mcp.dropped || 0) + " dropped by rotation") : "");
    var mbody = $("#m10_9McpBody");
    if(mbody){
      mbody.innerHTML = "";
      mrows.forEach(function(row){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(m10_9FmtTime(row.timestamp)) + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.tool) + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.callerKind ? (row.callerKind + " / " + row.callerId) : row.callerId) + '</td>' +
          '<td><span class="pill ' + (row.decision === "allow" ? "up" : (row.decision === "deny" ? "down" : "flat")) + '">' + escHtml(row.decision) + '</span></td>' +
          '<td style="font-size:12.5px">' + escHtml(row.reason || "—") + '</td>' +
          '<td class="mono" style="font-size:12.5px">' + escHtml(row.inputHash || "—") + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + (row.errorCode ? fmtNum(row.errorCode) : "—") + "</td>";
        mbody.appendChild(tr);
      });
    }
    var mempty2 = $("#m10_9McpEmpty");
    if(mempty2) mempty2.style.display = mrows.length === 0 ? "" : "none";
    m10_9SetText("#m10_9McpPage", m10_9McpPageLabel(m10_9Total, m10_9Offset, mrows.length));
    var prev = $("#m10_9McpPrevBtn");
    if(prev) prev.disabled = m10_9Offset <= 0;
    var next = $("#m10_9McpNextBtn");
    if(next) next.disabled = (m10_9Offset + mrows.length) >= m10_9Total;
    m10_9ShowError("");
  }
  function m10_9LoadAudit(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return; /* adminHeaders already toasted */
    }
    var opts = headers ? {headers: headers} : {};
    fetch("/dashboard/audit?limit=" + m10_9Limit + "&offset=" + m10_9Offset, opts).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; });
    }).then(function(res){
      if(res.status === 401 || res.status === 403){ m10_9ShowKeyCard(true); m10_9ShowError(""); return; }
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        m10_9ShowError("Could not load audit: " + msg);
        return;
      }
      m10_9Keyed = !!useKey;
      m10_9ShowKeyCard(false);
      m10_9RenderAudit(res.body || {});
    }).catch(function(){
      m10_9ShowError("Could not load audit — the feed did not answer. Values above are stale or empty, not measured.");
    });
  }
  var m10_9RefreshBtn = $("#m10_9RefreshBtn");
  if(m10_9RefreshBtn){ m10_9RefreshBtn.addEventListener("click", function(){ m10_9LoadAudit(m10_9Keyed); }); }
  var m10_9LoadBtn = $("#m10_9LoadBtn");
  if(m10_9LoadBtn){ m10_9LoadBtn.addEventListener("click", function(){ m10_9Offset = 0; m10_9LoadAudit(true); }); }
  var m10_9McpPrevBtn = $("#m10_9McpPrevBtn");
  if(m10_9McpPrevBtn){ m10_9McpPrevBtn.addEventListener("click", function(){ if(m10_9Offset > 0){ m10_9Offset = Math.max(0, m10_9Offset - m10_9Limit); m10_9LoadAudit(m10_9Keyed); } }); }
  var m10_9McpNextBtn = $("#m10_9McpNextBtn");
  if(m10_9McpNextBtn){ m10_9McpNextBtn.addEventListener("click", function(){ if((m10_9Offset + m10_9Limit) < m10_9Total){ m10_9Offset += m10_9Limit; m10_9LoadAudit(m10_9Keyed); } }); }
  /* M10-9-END */

  /* ---------- M10-12 Webhooks: list / create / edit / delete ----------
     Live against GET/POST /api/webhooks and PUT/DELETE
     /api/webhooks/{id} (registerWebhooksRoutes,
     internal/server/webhooks_api.go). GET is admin-scoped, so the
     first load tries without a key and, on 401, shows the
     load-with-key row instead of a fake empty list. POST, PUT and
     DELETE go through the shared adminHeaders() helper. Edit is a
     partial PUT: the form sends only the URL, events and — when a
     new one is typed — the signing secret; a blank secret field
     keeps the stored secret, which is never displayed, while the
     "Clear secret" checkbox sends {"secret":""} to remove it
     (clear wins over a typed secret). Opening an id that is no
     longer in the loaded list toasts and reloads the list. Save
     disables its button while the PUT is in flight (cosmetic:
     the PUT is idempotent) and re-enables it when it settles.
     Delivery has no log endpoint, so no per-delivery status is
     rendered. */
  var m10_12Keyed = false;
  var m10_12CurrentWebhooks = [];
  var m10_12EditId = null;
  function m10_12EditFormError(msg){
    var el = $("#m10_12EditFormError"); if(!el) return;
    if(msg){ el.textContent = msg; el.style.display = ""; }
    else { el.textContent = ""; el.style.display = "none"; }
  }
  /* Open the edit form for one registration, pre-filled from the
     last loaded list. The secret is never in the list payload
     (the server only reports has_secret), so the secret field
     always starts blank: blank means "keep the stored secret"
     unless "Clear secret" is ticked, which sends {"secret":""}
     and removes it. A stale id (a row deleted since the list
     was loaded) toasts and reloads the list instead of failing
     silently — the list is reloaded after every mutation, so
     this only fires on a genuinely stale row. */
  function m10_12OpenEdit(id){
    var w = null;
    m10_12CurrentWebhooks.forEach(function(x){ if(x.id === id) w = x; });
    if(!w){ toast("That webhook is no longer in the list — reloading the list."); m10_12LoadWebhooks(m10_12Keyed); return; }
    m10_12EditId = w.id;
    var label = $("#m10_12EditIdLabel");
    if(label) label.textContent = w.id || "";
    var urlEl = $("#m10_12EditUrlInput");
    if(urlEl) urlEl.value = w.url || "";
    var q = $("#m10_12EditEventQuota");
    if(q) q.checked = (w.events || []).indexOf("quota.exceeded") !== -1;
    var b = $("#m10_12EditEventBudget");
    if(b) b.checked = (w.events || []).indexOf("budget.warning") !== -1;
    var s = $("#m10_12EditSecretInput");
    if(s) s.value = "";
    var clearEl = $("#m10_12ClearSecret");
    if(clearEl) clearEl.checked = false;
    m10_12EditFormError(null);
    var card = $("#m10_12EditCard");
    if(card){ card.style.display = ""; card.scrollIntoView({block: "nearest"}); }
    if(urlEl) urlEl.focus();
  }
  function m10_12CloseEdit(){
    m10_12EditId = null;
    var card = $("#m10_12EditCard");
    if(card) card.style.display = "none";
    m10_12EditFormError(null);
  }
  function m10_12CollectEditEvents(){
    var ev = [];
    if($("#m10_12EditEventQuota") && $("#m10_12EditEventQuota").checked) ev.push("quota.exceeded");
    if($("#m10_12EditEventBudget") && $("#m10_12EditEventBudget").checked) ev.push("budget.warning");
    return ev;
  }
  /* Save the edit as a partial PUT: URL + events always, secret
     only when a new one was typed (blank keeps the stored one)
     or when "Clear secret" is ticked (sends {"secret":""}, which
     the backend treats as clearing it — see
     TestM819UpdatePartial). Clear wins over a typed secret: if
     both are given, the checkbox wins and the secret is removed.
     The Save button is disabled while the PUT is in flight so a
     double-click cannot send two identical PUTs; this is cosmetic
     robustness only — the PUT is an idempotent partial update, so
     a duplicate would be harmless. The button is re-enabled in
     .finally, so it recovers on success and on error alike.
     The handler re-validates the URL and events and never echoes
     the secret; errors are the server's own message, verbatim. */
  function m10_12SaveEdit(){
    if(!m10_12EditId) return;
    var urlEl = $("#m10_12EditUrlInput");
    var url = urlEl ? urlEl.value.trim() : "";
    var events = m10_12CollectEditEvents();
    if(!url){ m10_12EditFormError("Target URL is required."); return; }
    if(events.length === 0){ m10_12EditFormError("Subscribe to at least one event (quota.exceeded or budget.warning)."); return; }
    var headers = adminHeaders();
    if(!headers) return; /* adminHeaders already toasted */
    var payload = {url: url, events: events};
    var secretEl = $("#m10_12EditSecretInput");
    var secret = secretEl ? secretEl.value : "";
    var clearEl = $("#m10_12ClearSecret");
    var clearSecret = !!(clearEl && clearEl.checked);
    if(clearSecret) payload.secret = "";
    else if(secret) payload.secret = secret;
    m10_12EditFormError(null);
    var id = m10_12EditId;
    var saveBtn = $("#m10_12EditSaveBtn");
    if(saveBtn) saveBtn.disabled = true;
    fetch("/api/webhooks/" + encodeURIComponent(id), {method: "PUT", headers: headers, body: JSON.stringify(payload)}).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; });
    }).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Save failed (HTTP " + res.status + ")");
        m10_12EditFormError(msg);
        return;
      }
      m10_12CloseEdit();
      toast("Webhook updated.");
      m10_12LoadWebhooks(m10_12Keyed);
    }).catch(function(){
      m10_12EditFormError("Save failed: the server did not answer.");
    }).finally(function(){
      if(saveBtn) saveBtn.disabled = false;
    });
  }
  function m10_12FormError(msg){
    var el = $("#m10_12FormError"); if(!el) return;
    if(msg){ el.textContent = msg; el.style.display = ""; }
    else { el.textContent = ""; el.style.display = "none"; }
  }
  function m10_12Status(msg){
    var el = $("#m10_12Status"); if(!el) return;
    if(msg){ el.textContent = msg; el.style.display = "block"; }
    else { el.style.display = "none"; }
  }
  function m10_12CollectEvents(){
    var ev = [];
    if($("#m10_12EventQuota") && $("#m10_12EventQuota").checked) ev.push("quota.exceeded");
    if($("#m10_12EventBudget") && $("#m10_12EventBudget").checked) ev.push("budget.warning");
    return ev;
  }
  function m10_12RenderWebhooks(list){
    m10_12CurrentWebhooks = Array.isArray(list) ? list : [];
    var body = $("#m10_12TableBody");
    var count = $("#m10_12Count");
    var empty = $("#m10_12Empty");
    var keyRow = $("#m10_12KeyRow");
    if(keyRow) keyRow.style.display = "none";
    if(count) count.textContent = list.length + (list.length === 1 ? " webhook" : " webhooks");
    if(empty) empty.style.display = list.length === 0 ? "block" : "none";
    if(!body) return;
    body.innerHTML = "";
    list.forEach(function(w){
      var tr = document.createElement("tr");
      var ev = (Array.isArray(w.events) ? w.events : []).map(function(e){ return escHtml(e); }).join(" · ");
      tr.innerHTML =
        '<td class="mono" style="font-size:12.5px">' + escHtml(w.id || "") + '</td>' +
        '<td class="mono" style="font-size:12.5px; word-break:break-all">' + escHtml(w.url || "") + '</td>' +
        '<td class="mono" style="font-size:12.5px">' + (ev || "—") + '</td>' +
        '<td>' + (w.has_secret ? '<span class="pill flat">Secret set</span>' : '<span class="sub">No secret</span>') + '</td>' +
        '<td><button class="btn small" type="button" data-webhook-edit="' + escHtml(w.id || "") + '">Edit</button> ' +
        '<button class="btn small danger" type="button" data-webhook-delete="' + escHtml(w.id || "") + '">Delete</button></td>';
      body.appendChild(tr);
    });
  }
  function m10_12LoadWebhooks(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return; /* adminHeaders already toasted */
    }
    var opts = headers ? {headers: headers} : undefined;
    fetch("/api/webhooks", opts).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; });
    }).then(function(res){
      if(res.status === 401 || res.status === 403){
        var keyRow = $("#m10_12KeyRow");
        if(keyRow) keyRow.style.display = "block";
        m10_12Status("");
        return;
      }
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Request failed (HTTP " + res.status + ")");
        m10_12Status("Could not load webhooks: " + msg);
        return;
      }
      m10_12Keyed = !!useKey;
      m10_12Status("");
      m10_12RenderWebhooks(Array.isArray(res.body.webhooks) ? res.body.webhooks : []);
    }).catch(function(){
      m10_12Status("Could not load webhooks — the server did not answer.");
    });
  }
  function m10_12CreateWebhook(){
    var urlEl = $("#m10_12UrlInput");
    var url = urlEl ? urlEl.value.trim() : "";
    var events = m10_12CollectEvents();
    if(!url){ m10_12FormError("Target URL is required."); return; }
    if(events.length === 0){ m10_12FormError("Subscribe to at least one event (quota.exceeded or budget.warning)."); return; }
    var headers = adminHeaders();
    if(!headers) return; /* adminHeaders already toasted */
    var payload = {url: url, events: events};
    var secretEl = $("#m10_12SecretInput");
    var secret = secretEl ? secretEl.value : "";
    if(secret) payload.secret = secret;
    m10_12FormError(null);
    fetch("/api/webhooks", {method: "POST", headers: headers, body: JSON.stringify(payload)}).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; });
    }).then(function(res){
      if(!res.ok){
        /* The server's own message is shown verbatim: for a
           localhost target it is the honest loopback rejection
           (rejected by default; register through the config file). */
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Create failed (HTTP " + res.status + ")");
        m10_12FormError(msg);
        return;
      }
      if(urlEl) urlEl.value = "";
      if(secretEl) secretEl.value = "";
      toast("Webhook created.");
      m10_12LoadWebhooks(m10_12Keyed);
    }).catch(function(){
      m10_12FormError("Create failed: the server did not answer.");
    });
  }
  function m10_12DeleteWebhook(id){
    if(!id) return;
    if(!window.confirm("Delete this webhook?\n\nDeliveries to its URL stop immediately. This cannot be undone.")) return;
    var headers = adminHeaders();
    if(!headers) return; /* adminHeaders already toasted */
    fetch("/api/webhooks/" + encodeURIComponent(id), {method: "DELETE", headers: headers}).then(function(r){
      return r.json().then(function(j){ return {ok: r.ok, status: r.status, body: j}; });
    }).then(function(res){
      if(!res.ok){
        var msg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Delete failed (HTTP " + res.status + ")");
        toast(msg);
        return;
      }
      toast("Webhook deleted.");
      m10_12LoadWebhooks(m10_12Keyed);
    }).catch(function(){
      toast("Delete failed: the server did not answer.");
    });
  }
  var m10_12RefreshBtn = $("#m10_12RefreshBtn");
  if(m10_12RefreshBtn){ m10_12RefreshBtn.addEventListener("click", function(){ m10_12LoadWebhooks(m10_12Keyed); }); }
  var m10_12CreateBtn = $("#m10_12CreateBtn");
  if(m10_12CreateBtn){ m10_12CreateBtn.addEventListener("click", m10_12CreateWebhook); }
  var m10_12LoadKeyBtn = $("#m10_12LoadKeyBtn");
  if(m10_12LoadKeyBtn){ m10_12LoadKeyBtn.addEventListener("click", function(){ m10_12LoadWebhooks(true); }); }
  var m10_12EmptyCreateBtn = $("#m10_12EmptyCreateBtn");
  if(m10_12EmptyCreateBtn){ m10_12EmptyCreateBtn.addEventListener("click", function(){ var el = $("#m10_12UrlInput"); if(el) el.focus(); }); }
  var m10_12EditSaveBtn = $("#m10_12EditSaveBtn");
  if(m10_12EditSaveBtn){ m10_12EditSaveBtn.addEventListener("click", m10_12SaveEdit); }
  var m10_12EditCancelBtn = $("#m10_12EditCancelBtn");
  if(m10_12EditCancelBtn){ m10_12EditCancelBtn.addEventListener("click", m10_12CloseEdit); }
  var m10_12TableBody = $("#m10_12TableBody");
  if(m10_12TableBody){ m10_12TableBody.addEventListener("click", function(ev){
    var editBtn = ev.target && ev.target.closest ? ev.target.closest("[data-webhook-edit]") : null;
    if(editBtn){ m10_12OpenEdit(editBtn.getAttribute("data-webhook-edit")); return; }
    var btn = ev.target && ev.target.closest ? ev.target.closest("[data-webhook-delete]") : null;
    if(btn) m10_12DeleteWebhook(btn.getAttribute("data-webhook-delete"));
  }); }

  /* ---------- Concurrency: live limiter state + TFO probe ---------- */
  /* Every number comes from GET /dashboard/concurrency — the real
     per-provider Gradient2 state (cap, in-flight, smoothed RTT vs
     baseline, samples, shed calls) and the probed TFO state for
     this platform. Providers with no traffic yet show the initial
     cap with zero samples and no RTT; nothing is pre-filled. */
  function fmtMs(v){ return (v == null || v === 0) ? "—" : (Number(v) >= 100 ? Math.round(Number(v)) + " ms" : Number(v).toFixed(1) + " ms"); }
  function loadConcurrency(){
    fetch("/dashboard/concurrency").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var tfo = d.tfo || {};
      var pill = $("#tfoPill");
      if(pill) pill.textContent = tfo.active ? "Active" : (tfo.supported ? "Supported, kernel off" : "Not available");
      var detail = $("#tfoDetail");
      if(detail){
        detail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">' + escHtml(tfo.reason || "No probe result.") + '</p>' +
          '<p style="margin:8px 0 0; font-size:13px; color:var(--text-2)">Platform <span class="mono" style="color:var(--text)">' + escHtml(tfo.platform || "—") + '</span>' +
          (tfo.kernel_known ? ' · kernel <span class="mono" style="color:var(--text)">net.ipv4.tcp_fastopen=' + escHtml(tfo.kernel_value || "") + '</span>' : '') +
          ' · dial attempts <b class="mono" style="color:var(--text)">' + fmtNum(tfo.dial_attempts) + '</b> · refused <b class="mono" style="color:var(--text)">' + fmtNum(tfo.dial_errors) + '</b> (a refused option falls back to a normal handshake — it never fails a request).</p>';
      }
      var list = Array.isArray(d.providers) ? d.providers : [];
      var body = $("#concBody"); if(body) body.innerHTML = "";
      list.forEach(function(p){
        var grad = (p.baseline_ms > 0 && p.rtt_ms > 0) ? (p.baseline_ms / p.rtt_ms) : null;
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td><span style="font-weight:600">' + escHtml(p.name || p.provider_id) + '</span>' +
          (p.samples === 0 ? '<div style="font-size:11.5px; color:var(--text-3)">No traffic yet</div>' : '') + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.in_flight) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + Number(p.limit || 0).toFixed(1) + '</td>' +
          '<td class="num" style="color:var(--text-2)">' + fmtMs(p.rtt_ms) + '</td>' +
          '<td class="num" style="color:var(--text-2)">' + fmtMs(p.baseline_ms) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + (grad == null ? "—" : grad.toFixed(2)) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.samples) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.rejected) + '</td>';
        if(body) body.appendChild(tr);
      });
      var empty = $("#concEmpty");
      if(empty) empty.style.display = list.length ? "none" : "block";
      var meta = $("#concMeta");
      if(meta){
        var totalShed = list.reduce(function(a, p){ return a + (p.rejected || 0); }, 0);
        meta.textContent = list.length
          ? list.length + " provider" + (list.length === 1 ? "" : "s") + " · " + fmtNum(totalShed) + " call" + (totalShed === 1 ? "" : "s") + " shed"
          : "No traffic yet";
      }
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  var concBtn = $("#concRefreshBtn");
  if(concBtn){ concBtn.addEventListener("click", loadConcurrency); }
  /* Refresh while the section is open, so a slowdown shows up
     without reopening the page. */
  setInterval(function(){
    var v = $("#view-concurrency");
    if(v && v.classList.contains("on")) loadConcurrency();
  }, 5000);

  /* ---------- Connection pools: live warm-pool state + sizing ---------- */
  /* Every number comes from GET /dashboard/pools — the real
     per-(provider, key) counters (idle/total connections, requests,
     dials, reused) plus the Little's Law sizing in force (formula,
     inputs, derived size). The key column shows only the key
     fingerprint, never the key. A provider with no pool row has
     never been dialed; nothing is pre-filled. */
  function loadPools(){
    fetch("/dashboard/pools").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var s = d.sizing || {};
      var pill = $("#poolsSizePill");
      if(pill) pill.textContent = (s.per_host_override > 0)
        ? "Override: " + fmtNum(s.per_host_override) + " idle"
        : "Derived: " + fmtNum(s.derived_size) + " idle";
      var sizing = $("#poolsSizing");
      if(sizing){
        sizing.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)"><span class="mono" style="color:var(--text)">' + escHtml(s.formula || "N = ceil(expected_rps * expected_latency_ms / 1000)") + '</span></p>' +
          '<p style="margin:8px 0 0; font-size:13px; color:var(--text-2)">Expected rate <b class="mono" style="color:var(--text)">' + escHtml(String(s.expected_rps)) + ' req/s</b>' +
          ' · mean hold time <b class="mono" style="color:var(--text)">' + escHtml(String(s.expected_latency_ms)) + ' ms</b>' +
          ' · derived size <b class="mono" style="color:var(--text)">' + fmtNum(s.derived_size) + '</b>' +
          ' · floor <b class="mono" style="color:var(--text)">' + fmtNum(s.min_conns) + '</b>' +
          ' · ceiling <b class="mono" style="color:var(--text)">' + fmtNum(s.max_conns) + '</b>' +
          (s.per_host_override > 0 ? ' · explicit override <b class="mono" style="color:var(--text)">' + fmtNum(s.per_host_override) + '</b> (derivation not used)' : '') +
          ' — tune in the config <span class="mono" style="color:var(--text)">pools</span> block.</p>';
      }
      var list = Array.isArray(d.pools) ? d.pools : [];
      var body = $("#poolsBody"); if(body) body.innerHTML = "";
      list.forEach(function(p){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td><span style="font-weight:600">' + escHtml(p.name || p.provider_id) + '</span>' +
          (p.requests === 0 ? '<div style="font-size:11.5px; color:var(--text-3)">Never dialed</div>' : '') + '</td>' +
          '<td class="mono" style="font-size:12.5px; color:var(--text-2)">' + (p.key_fingerprint ? escHtml(p.key_fingerprint) : "—") + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.max_idle) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.idle) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.total) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.requests) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.dials) + '</td>' +
          '<td class="num mono" style="font-size:12.5px">' + fmtNum(p.reused) + '</td>' +
          '<td>' + (p.warmed ? '<span class="pill up">Warm</span>' : '<span style="color:var(--text-3)">Cold</span>') + '</td>';
        if(body) body.appendChild(tr);
      });
      var empty = $("#poolsEmpty");
      if(empty) empty.style.display = list.length ? "none" : "block";
      var meta = $("#poolsMeta");
      if(meta){
        var totalReused = list.reduce(function(a, p){ return a + (p.reused || 0); }, 0);
        var totalDials = list.reduce(function(a, p){ return a + (p.dials || 0); }, 0);
        meta.textContent = list.length
          ? list.length + " pool" + (list.length === 1 ? "" : "s") + " · " + fmtNum(totalReused) + " re-dial" + (totalReused === 1 ? "" : "s") + " avoided · " + fmtNum(totalDials) + " dial" + (totalDials === 1 ? "" : "s")
          : "No traffic yet";
      }
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  var poolsBtn = $("#poolsRefreshBtn");
  if(poolsBtn){ poolsBtn.addEventListener("click", loadPools); }
  /* Refresh while the section is open, so a warm-up shows up
     without reopening the page. */
  setInterval(function(){
    var v = $("#view-pools");
    if(v && v.classList.contains("on")) loadPools();
  }, 5000);

  /* ---------- Route guards: live tier table + status ---------- */
  /* Everything comes from GET /dashboard/guard — the real route
     classification from the server's guard table plus live status
     (loopback enforcement, bootstrap state, denial count). No tier
     or route is hard-coded here: if the server classifies a new
     route, this section shows it. Before the feed answers, the
     tables stay empty and the status card keeps its honest
     "no status yet" text. */
  function guardTierRows(tbodyId, routes, authCol){
    var body = $(tbodyId); if(!body) return;
    body.innerHTML = "";
    (routes || []).forEach(function(r){
      var tr = document.createElement("tr");
      var third = authCol
        ? (r.auth_exempt ? "No key — explicitly off (no secrets)" : "Gateway key required")
        : escHtml(r.description || "");
      if(r.spawn_capable && !authCol){
        third += ' <span class="tag hot">spawn-capable</span>';
      }
      if(r.bootstrap){
        third += ' <span class="tag">first-key setup</span>';
      }
      tr.innerHTML =
        '<td class="mono" style="font-size:12.5px">' + escHtml(r.method || "") + '</td>' +
        '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(r.path || "") + '</td>' +
        '<td style="color:var(--text-2)">' + third + '</td>';
      body.appendChild(tr);
    });
  }
  function loadGuard(){
    fetch("/dashboard/guard").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var tiers = {};
      (d.tiers || []).forEach(function(t){ tiers[t.tier] = t; });
      var local = tiers.LOCAL_ONLY || {};
      var prot = tiers.ALWAYS_PROTECTED || {};
      var mgmt = tiers.MANAGEMENT || {};
      if(local.description){ var ld = $("#guardTierLocalDesc"); if(ld) ld.textContent = local.description; }
      if(prot.description){ var pd = $("#guardTierProtectedDesc"); if(pd) pd.textContent = prot.description; }
      if(mgmt.description){ var md = $("#guardTierMgmtDesc"); if(md) md.textContent = mgmt.description; }
      var pats = d.spawn_capable_patterns || [];
      var patEl = $("#guardPatterns");
      if(patEl){
        patEl.innerHTML = pats.length
          ? '<p style="margin:0 0 6px; font-size:13.5px; color:var(--text-2)">Spawn-capable paths — any route under one must be Tier 1:</p>' +
            pats.map(function(p){ return '<span class="mono" style="display:inline-block; margin:0 6px 6px 0; padding:2px 8px; border:1px solid var(--border); border-radius:8px; font-size:12.5px">' + escHtml(p) + '</span>'; }).join("")
          : '<p style="margin:0; font-size:13.5px; color:var(--text-2)">No spawn-capable patterns reported.</p>';
      }
      guardTierRows("#guardTierLocal", local.routes, false);
      guardTierRows("#guardTierProtected", prot.routes, false);
      guardTierRows("#guardTierMgmt", mgmt.routes, true);
      var st = d.status || {};
      var pill = $("#guardPill");
      if(pill) pill.textContent = st.loopback_only_enforced ? "Enforced" : "Not enforced";
      var detail = $("#guardDetail");
      if(detail){
        /* Security refusals (CHECKLIST 246): real counts since
           start — a client Vertex override rejected, a write
           naming an unknown guardrail. Zero is the honest empty
           state, not a broken feed. */
        var sr = st.security_refusals || {};
        var secLine = '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)\">Security refusals since start: client Vertex overrides rejected <b class="mono" style="color:var(--text)">' + fmtNum(sr["vertex-override"] || 0) + '</b> · writes naming an unknown guardrail <b class="mono" style="color:var(--text)">' + fmtNum(sr["unknown-guardrail"] || 0) + '</b>.</p>';
        detail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Loopback-only enforcement is <b style="color:var(--text)">active</b> — Tier 1 routes refuse non-loopback peers. Listening on <span class="mono" style="color:var(--text)">' + escHtml(st.listen || "unknown") + '</span>.</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">Bootstrap (first-key setup): <b style="color:var(--text)">' + (st.bootstrap_pending ? "pending — no gateway key exists yet" : "complete — a gateway key already exists") + '</b>' +
          ' · Tier 3 auth relaxed: <b style="color:var(--text)">' + (st.auth_relaxed ? "yes" : "no") + '</b>' +
          ' · Tier 1 refusals since start: <b class="mono" style="color:var(--text)">' + fmtNum(st.local_only_denials) + '</b>.</p>' + secLine;
      }
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  var guardBtn = $("#guardRefreshBtn");
  if(guardBtn){ guardBtn.addEventListener("click", loadGuard); }
  /* Refresh while the section is open, so a refused spawn attempt
     shows up in the denial count without reopening the page. */
  setInterval(function(){
    var v = $("#view-settings");
    if(v && v.classList.contains("on")) loadGuard();
  }, 5000);

  /* ---------- Route guards: local TCP tunnel + DB export ---------- */
  /* Both talk to real Tier 1 / Tier 2 endpoints. The gateway key is
     typed fresh into the card's own field for each action, sent once
     with that request, and cleared afterwards — the dashboard never
     stores it, and the tunnel status is not auto-polled (polling
     would need a stored key). The tunnel forwards bytes only; the
     export downloads a redacted JSON file, never secrets. */
  function renderTunnel(d){
    var pill = $("#tunnelPill");
    var detail = $("#tunnelDetail");
    if(!d) return;
    if(pill) pill.textContent = d.running ? "Running" : "Stopped";
    if(!detail) return;
    if(d.running){
      detail.innerHTML = '<p style="margin:0">Tunnel is <b style="color:var(--text)">running</b> — listening on <span class="mono" style="color:var(--text)">' + escHtml(d.listen || "") + '</span>, forwarding to <span class="mono" style="color:var(--text)">' + escHtml(d.target || "") + '</span>.</p>' +
        '<p style="margin:8px 0 0">Forwarded so far: <b class="mono" style="color:var(--text)">' + fmtNum(d.bytes_total) + '</b> bytes (' + fmtNum(d.bytes_up) + ' up · ' + fmtNum(d.bytes_down) + ' down) · active connections: <b class="mono" style="color:var(--text)">' + fmtNum(d.active_connections) + '</b>.</p>';
    } else {
      detail.innerHTML = '<p style="margin:0">Tunnel is <b style="color:var(--text)">stopped</b>' + (d.listen ? ' — last run listened on <span class="mono" style="color:var(--text)">' + escHtml(d.listen) + '</span> → <span class="mono" style="color:var(--text)">' + escHtml(d.target || "") + '</span> and forwarded <b class="mono" style="color:var(--text)">' + fmtNum(d.bytes_total) + '</b> bytes.' : '.') + '</p>';
    }
  }
  function tunnelErrMsg(r, d){
    if(d && d.error && d.error.message) return d.error.message;
    return "Request failed (HTTP " + r.status + ")";
  }
  function tunnelCall(method, path, body, done){
    var keyEl = $("#tunnelKeyInput");
    var key = keyEl ? keyEl.value.trim() : "";
    var msg = $("#tunnelMsg");
    if(!key){ if(msg) msg.textContent = "Enter your gateway key first — never stored."; return; }
    if(msg) msg.textContent = "Working…";
    fetch(path, {
      method: method,
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + key},
      body: body ? JSON.stringify(body) : undefined
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(keyEl) keyEl.value = ""; /* never retain the typed key */
      if(!res.ok){
        if(msg) msg.textContent = tunnelErrMsg(res, res.body);
        return;
      }
      renderTunnel(res.body);
      if(msg) msg.textContent = "";
      if(done) done(res.body);
    }).catch(function(err){
      if(keyEl) keyEl.value = "";
      if(msg) msg.textContent = "Request failed: " + err.message;
    });
  }
  var tunnelStatusBtn = $("#tunnelStatusBtn");
  if(tunnelStatusBtn){ tunnelStatusBtn.addEventListener("click", function(){ tunnelCall("GET", "/admin/tunnel/status", null, null); }); }
  var tunnelStartBtn = $("#tunnelStartBtn");
  if(tunnelStartBtn){ tunnelStartBtn.addEventListener("click", function(){
    var target = $("#tunnelTargetInput").value.trim();
    var portRaw = $("#tunnelPortInput").value.trim();
    var port = portRaw === "" ? 0 : parseInt(portRaw, 10);
    if(isNaN(port) || port < 0 || port > 65535){ $("#tunnelMsg").textContent = "Port must be 0 (auto) or 1–65535."; return; }
    tunnelCall("POST", "/admin/tunnel/start", {target: target, listen_port: port}, function(d){
      toast("Tunnel started on " + (d && d.listen ? d.listen : "a loopback port"));
    });
  }); }
  var tunnelStopBtn = $("#tunnelStopBtn");
  if(tunnelStopBtn){ tunnelStopBtn.addEventListener("click", function(){
    tunnelCall("POST", "/admin/tunnel/stop", null, function(d){
      toast("Tunnel stopped — " + fmtNum(d ? d.bytes_total : 0) + " bytes forwarded");
    });
  }); }
  /* DB export: POST /admin/db/export (Tier 2) with the typed phrase
     EXPORT, then the response blob is downloaded with the filename
     the server sets in Content-Disposition. Key + phrase are cleared
     after the attempt, whether it succeeds or fails. */
  var dbExportBtn = $("#dbExportBtn");
  if(dbExportBtn){ dbExportBtn.addEventListener("click", function(){
    var keyEl = $("#dbExportKeyInput");
    var confirmEl = $("#dbExportConfirmInput");
    var msg = $("#dbExportMsg");
    var key = keyEl ? keyEl.value.trim() : "";
    var phrase = confirmEl ? confirmEl.value : "";
    if(!key){ if(msg) msg.textContent = "Enter your gateway key first — never stored."; return; }
    if(phrase !== "EXPORT"){ if(msg) msg.textContent = "Type EXPORT exactly to confirm the export."; return; }
    if(msg) msg.textContent = "Preparing download…";
    fetch("/admin/db/export", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + key},
      body: JSON.stringify({confirm: "EXPORT"})
    }).then(function(r){
      if(!r.ok){
        return r.json().then(function(d){ throw new Error((d && d.error && d.error.message) ? d.error.message : ("Export failed (HTTP " + r.status + ")")); }, function(){ throw new Error("Export failed (HTTP " + r.status + ")"); });
      }
      var disp = r.headers.get("Content-Disposition") || "";
      var m = /filename="([^"]+)"/.exec(disp);
      var name = m ? m[1] : "codvian-router-db-export.json";
      return r.blob().then(function(blob){ return {blob: blob, name: name}; });
    }).then(function(res){
      var url = URL.createObjectURL(res.blob);
      var a = document.createElement("a");
      a.href = url; a.download = res.name;
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(function(){ URL.revokeObjectURL(url); }, 1000);
      if(msg) msg.textContent = "Downloaded " + res.name + " — secrets redacted, usage history preserved.";
      toast("DB export downloaded");
    }).catch(function(err){
      if(msg) msg.textContent = err.message;
    }).finally(function(){
      if(keyEl) keyEl.value = "";
      if(confirmEl) confirmEl.value = "";
    });
  }); }
  /* DB import: POST /admin/db/import (Tier 2) with the typed phrase
     IMPORT and the export file as multipart/form-data (no
     Content-Type header — the browser sets the boundary). The
     server merges the file's usage history into the ledger:
     existing history is preserved, duplicates are skipped, a
     corrupt file imports nothing — and the response says exactly
     how many events were imported and skipped, which the message
     shows verbatim. Key + phrase + file are cleared after the
     attempt, whether it succeeds or fails. */
  var dbImportBtn = $("#dbImportBtn");
  if(dbImportBtn){ dbImportBtn.addEventListener("click", function(){
    var fileEl = $("#dbImportFileInput");
    var keyEl = $("#dbImportKeyInput");
    var confirmEl = $("#dbImportConfirmInput");
    var msg = $("#dbImportMsg");
    var file = (fileEl && fileEl.files) ? fileEl.files[0] : null;
    var key = keyEl ? keyEl.value.trim() : "";
    var phrase = confirmEl ? confirmEl.value : "";
    if(!file){ if(msg) msg.textContent = "Choose a DB export file first."; return; }
    if(!key){ if(msg) msg.textContent = "Enter your gateway key first — never stored."; return; }
    if(phrase !== "IMPORT"){ if(msg) msg.textContent = "Type IMPORT exactly to confirm the import."; return; }
    if(msg) msg.textContent = "Importing…";
    var form = new FormData();
    form.append("file", file);
    form.append("confirm", "IMPORT");
    fetch("/admin/db/import", {
      method: "POST",
      headers: {"Authorization": "Bearer " + key},
      body: form
    }).then(function(r){
      return r.json().then(function(d){ return {ok: r.ok, status: r.status, body: d}; }, function(){ return {ok: r.ok, status: r.status, body: null}; });
    }).then(function(res){
      if(!res.ok){
        var errMsg = (res.body && res.body.error && res.body.error.message) ? res.body.error.message : ("Import failed (HTTP " + res.status + ")");
        if(msg) msg.textContent = errMsg;
        return;
      }
      var d = res.body || {};
      if(msg) msg.textContent = "Imported " + fmtNum(d.imported) + " event(s), skipped " + fmtNum(d.duplicates_skipped) + " duplicate(s) — the ledger now holds " + fmtNum(d.total_requests) + " request(s). Existing history was preserved.";
      toast("DB import complete — " + fmtNum(d.imported) + " event(s) merged");
    }).catch(function(err){
      if(msg) msg.textContent = "Request failed: " + err.message;
    }).finally(function(){
      if(keyEl) keyEl.value = "";
      if(confirmEl) confirmEl.value = "";
      if(fileEl) fileEl.value = "";
    });
  }); }

  /* ---------- DB wipe: two-step arm + fire ---------- */
  /* Step 1 arms the wipe (key + typed phrase) and the server
     issues a single-use confirmation token; step 2 fires the wipe
     (key + phrase + token). The token is held in a JS variable
     only — never rendered anywhere, never stored — and is cleared
     after the wipe attempt, on cancel, or on any failure. The
     key and phrase fields stay filled between the two steps (one
     wipe action, two requests) and are cleared the same way. A
     cancelled arm leaves the server-side token to expire unused
     after 5 minutes; discarding it here is the safe choice. */
  var dbWipeToken = null;
  function dbWipeReset(msg){
    dbWipeToken = null;
    var armBtn = $("#dbWipeArmBtn"), fireBtn = $("#dbWipeBtn"), cancelBtn = $("#dbWipeCancelBtn");
    if(armBtn) armBtn.disabled = false;
    if(fireBtn) fireBtn.disabled = true;
    if(cancelBtn) cancelBtn.hidden = true;
    var keyEl = $("#dbWipeKeyInput"), confirmEl = $("#dbWipeConfirmInput");
    if(keyEl) keyEl.value = "";
    if(confirmEl) confirmEl.value = "";
    if(msg !== undefined){ var m = $("#dbWipeMsg"); if(m) m.textContent = msg; }
  }
  function dbWipeErrText(r, fallback){
    return r.json().then(function(d){ throw new Error((d && d.error && d.error.message) ? d.error.message : fallback); }, function(){ throw new Error(fallback); });
  }
  var dbWipeArmBtn = $("#dbWipeArmBtn");
  if(dbWipeArmBtn){ dbWipeArmBtn.addEventListener("click", function(){
    var keyEl = $("#dbWipeKeyInput");
    var confirmEl = $("#dbWipeConfirmInput");
    var msg = $("#dbWipeMsg");
    var key = keyEl ? keyEl.value.trim() : "";
    var phrase = confirmEl ? confirmEl.value : "";
    if(!key){ if(msg) msg.textContent = "Enter your gateway key first — never stored."; return; }
    if(phrase !== "WIPE DATABASE"){ if(msg) msg.textContent = "Type WIPE DATABASE exactly to arm the wipe."; return; }
    if(msg) msg.textContent = "Arming…";
    fetch("/admin/db/wipe/arm", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + key},
      body: JSON.stringify({confirm: "WIPE DATABASE"})
    }).then(function(r){
      if(!r.ok) return dbWipeErrText(r, "Arm failed (HTTP " + r.status + ")");
      return r.json();
    }).then(function(d){
      if(!d || !d.confirmation_token) throw new Error("Arm failed: no confirmation token in the response.");
      dbWipeToken = d.confirmation_token;
      dbWipeArmBtn.disabled = true;
      var fireBtn = $("#dbWipeBtn"), cancelBtn = $("#dbWipeCancelBtn");
      if(fireBtn) fireBtn.disabled = false;
      if(cancelBtn) cancelBtn.hidden = false;
      if(msg) msg.textContent = "Armed — token valid 5 minutes. Step 2 cannot be undone.";
    }).catch(function(err){
      if(msg) msg.textContent = err.message;
    });
  }); }
  var dbWipeBtn = $("#dbWipeBtn");
  if(dbWipeBtn){ dbWipeBtn.addEventListener("click", function(){
    var keyEl = $("#dbWipeKeyInput");
    var msg = $("#dbWipeMsg");
    var key = keyEl ? keyEl.value.trim() : "";
    if(!dbWipeToken){ if(msg) msg.textContent = "Arm the wipe first — step 1 issues the single-use confirmation token."; return; }
    if(!key){ if(msg) msg.textContent = "Enter your gateway key first — never stored."; return; }
    if(msg) msg.textContent = "Wiping…";
    var token = dbWipeToken;
    fetch("/admin/db/wipe", {
      method: "POST",
      headers: {"Content-Type": "application/json", "Authorization": "Bearer " + key},
      body: JSON.stringify({confirm: "WIPE DATABASE", confirmation_token: token})
    }).then(function(r){
      if(!r.ok) return dbWipeErrText(r, "Wipe failed (HTTP " + r.status + ")");
      return r.json();
    }).then(function(d){
      var w = (d && d.wiped) || {};
      var done = "Database wiped — " + (w.usage_events || 0) + " usage event" + ((w.usage_events || 0) === 1 ? "" : "s") +
        ", " + (w.feedback_signals || 0) + " feedback signal" + ((w.feedback_signals || 0) === 1 ? "" : "s") +
        ", " + (w.health_history_samples || 0) + " probe samples deleted. Irreversible — providers, keys and config preserved.";
      dbWipeReset(done);
      toast("Database wiped");
      /* Refresh every live feed the wipe emptied: overview KPIs,
         recent requests, usage roll-up, provider history, guard. */
      loadOverview(); loadRecent(); loadUsage(); loadProviders(); loadGuard();
    }).catch(function(err){
      /* Any fire attempt spends the token (valid, expired or
         already used — the server consumes it before wiping), so
         a failure always resets to step 1: re-arm to try again. */
      dbWipeReset(err.message);
    });
  }); }
  var dbWipeCancelBtn = $("#dbWipeCancelBtn");
  if(dbWipeCancelBtn){ dbWipeCancelBtn.addEventListener("click", function(){
    dbWipeReset("Wipe cancelled — no data was deleted.");
  }); }

  /* ---------- Routing strategies: live global + per-chain pickers ---------- */
  /* Everything comes from GET /dashboard/strategies — the strategy
     list with its live weights, the global strategy, the per-chain
     overrides, the deadline budget, and the last real request's
     strategy. Nothing is hard-coded here: the picker options are
     built from the feed, a new model shows up as a chain, and a
     change POSTs back to the same endpoint. Before the feed
     answers, the selects stay empty and the cards keep their
     honest "no request yet" / "checking…" text. */
  var stratCache = null;
  /* Backend aliases (strategy.Parse, internal/strategy/strategy.go):
     a global set via the config file or a direct API POST may be an
     alias ("cheap") while the picker only offers canonical names
     from the feed. Canonicalise before matching, so the picker shows
     the effective strategy selected and its rule text, instead of a
     blank picker + the generic hint. Parse is case-insensitive and
     trims whitespace; this mirrors it. */
  var strategyAliases = {
    "cheap": "cheapest",
    "fast": "fastest",
    "reliable": "most-reliable",
    "latency": "least-latency",
    "eco": "cost-optimized",
    "custom": "custom-weights",
    "sla": "sla-aware"
  };
  function canonicalStrategy(id){
    if(!id) return id;
    var norm = String(id).toLowerCase().trim();
    return strategyAliases[norm] || norm;
  }
  function stratName(list, id){
    id = canonicalStrategy(id);
    for(var i = 0; i < (list || []).length; i++){ if(list[i].id === id) return list[i].name || id; }
    return id;
  }
  function stratRule(list, id){
    id = canonicalStrategy(id);
    for(var i = 0; i < (list || []).length; i++){ if(list[i].id === id) return list[i].rule || ""; }
    return "";
  }
  function buildStrategyOptions(sel, list, selected, includeInherit){
    if(!sel) return;
    var cur = sel.value;
    sel.innerHTML = "";
    if(includeInherit){
      var inh = document.createElement("option");
      inh.value = ""; inh.textContent = "Inherit global";
      sel.appendChild(inh);
    }
    (list || []).forEach(function(st){
      var opt = document.createElement("option");
      opt.value = st.id; opt.textContent = st.name || st.id;
      sel.appendChild(opt);
    });
    sel.value = canonicalStrategy(selected || cur) || "";
  }
  function saveStrategies(update){
    var stHeaders = adminHeaders();
    if(!stHeaders) return Promise.resolve(null);
    return fetch("/dashboard/strategies", {
      method: "POST",
      headers: stHeaders,
      body: JSON.stringify(update)
    }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(d){
      renderStrategies(d);
      toast("Routing strategy saved" + (d && d.persisted ? "" : " for this run only"));
    }).catch(function(){
      toast("Could not save the strategy — the picker is back to the live value");
      loadStrategies();
    });
  }
  /* Cost formatting for the per-chain table: null is "Price
     unknown" (never $0), a configured 0 is genuinely free, and
     sub-cent prices keep 4 decimals so $0.0025 never reads $0.00. */
  function fmtCost(v){
    if(v == null) return '<span style="color:var(--text-3)">Price unknown</span>';
    if(v === 0) return '<span class="mono">$0.00 (free)</span>';
    if(v < 0.01) return '<span class="mono">$' + Number(v).toFixed(4) + '</span>';
    return '<span class="mono">$' + Number(v).toFixed(2) + '</span>';
  }
  function renderStrategies(d){
    if(!d) return;
    stratCache = d;
    var list = Array.isArray(d.strategies) ? d.strategies : [];
    var globalSel = $("#globalStrategySel");
    buildStrategyOptions(globalSel, list, d.global_strategy || "balanced", false);
    var rule = $("#globalStrategyRule");
    if(rule) rule.textContent = stratRule(list, d.global_strategy || "balanced") || "How the global strategy scores providers.";
    var settingsSel = $("#strategySel");
    buildStrategyOptions(settingsSel, list, d.global_strategy || "balanced", false);
    var persisted = $("#stratPersisted");
    if(persisted) persisted.textContent = d.persisted ? "Saved to the config file" : "Runtime only — a restart restores the config file";
    var dl = $("#deadlineBudgetLine");
    if(dl){
      dl.textContent = (d.deadline_budget_ms > 0)
        ? "Deadline budget: " + d.deadline_budget_ms + " ms per combo — when spent, the combo stops with a clean 504 instead of burning more attempts."
        : "Deadline budget: off — requests are bounded only by the caller's timeout.";
    }
    var last = $("#stratLast");
    if(last){
      if(d.last){
        var when = d.last.at ? new Date(d.last.at).toLocaleTimeString() : "";
        last.innerHTML = '<p style="margin:0; font-size:14px">Strategy <b>' + escHtml(stratName(list, d.last.strategy)) + '</b> <span class="mono" style="color:var(--text-2)">(' + escHtml(d.last.strategy || "") + ')</span></p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">Model <span class="mono" style="color:var(--text)">' + escHtml(d.last.model || "—") + '</span>' +
          (d.last.provider ? ' → provider <b style="color:var(--text)">' + escHtml(d.last.provider) + '</b>' : ' · no provider served it') +
          (when ? ' · <span class="mono">' + escHtml(when) + '</span>' : '') + '</p>';
      } else {
        last.innerHTML = '<p style="color:var(--text-2)">No request yet — send one and its strategy appears here.</p>';
      }
    }
    var chains = Array.isArray(d.chains) ? d.chains : [];
    var body = $("#stratChainBody"); if(body) body.innerHTML = "";
    chains.forEach(function(c){
      var tr = document.createElement("tr");
      var sel = document.createElement("select");
      sel.className = "sel";
      sel.setAttribute("aria-label", "Strategy for chain " + c.model);
      buildStrategyOptions(sel, list, c.strategy || "", true);
      sel.addEventListener("change", function(){
        var update = {chains: {}};
        update.chains[c.model] = sel.value;
        saveStrategies(update);
      });
      var tdModel = document.createElement("td");
      tdModel.innerHTML = '<span class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(c.model) + '</span>';
      var tdSel = document.createElement("td");
      tdSel.appendChild(sel);
      var tdEff = document.createElement("td");
      tdEff.innerHTML = '<b>' + escHtml(stratName(list, c.effective_strategy)) + '</b>' +
        (c.strategy ? '' : ' <span style="font-size:12px; color:var(--text-3)">(inherited)</span>');
      var tdCost = document.createElement("td");
      tdCost.innerHTML = fmtCost(c.cost_usd_per_1m);
      var tdQuality = document.createElement("td");
            tdQuality.innerHTML = (c.quality == null)
              ? '<span style="color:var(--text-3)">No attempts yet</span>'
              : '<span class="mono">' + Math.round(c.quality * 100) + '%</span> <span style="font-size:12px; color:var(--text-3)">(' + fmtNum(c.quality_samples) + ' attempts)</span>';
            var tdOutQuality = document.createElement("td");
            tdOutQuality.innerHTML = (c.output_quality == null)
              ? '<span style="color:var(--text-3)">Unknown</span>'
              : '<span class="mono">' + Math.round(c.output_quality * 100) + '%</span> <span style="font-size:12px; color:var(--text-3)">(' + fmtNum(c.output_quality_samples) + ' outputs)</span>';
            tr.appendChild(tdModel); tr.appendChild(tdSel); tr.appendChild(tdEff); tr.appendChild(tdCost); tr.appendChild(tdQuality); tr.appendChild(tdOutQuality);
      if(body) body.appendChild(tr);
    });
    var empty = $("#stratChainEmpty");
    if(empty) empty.style.display = chains.length ? "none" : "block";
    var meta = $("#stratMeta");
    if(meta) meta.textContent = chains.length ? chains.length + " chain" + (chains.length === 1 ? "" : "s") + " · " + (d.priced_models ? d.priced_models + " with known prices (" + (d.price_source || "config") + ")" : "no prices configured — cost unknown, never $0") : "No chains yet";
    renderStrategyTrees(d);
  }
  /* Strategy trees (CHECKLIST 177): render the configured tree(s)
     verbatim from the feed — nested, one line per node — and the
     path to the leaf that served the last real request. Nothing
     is invented: no tree in the feed means the honest empty
     state, and no last-tree-path means no request has been
     served through a tree yet. */
  function renderTreeNode(node, depth){
    if(!node) return "";
    var pad = depth * 18;
    var kids = Array.isArray(node.children) ? node.children : [];
    if(kids.length){
      var html = '<div style="margin-left:' + pad + 'px; padding:2px 0"><span class="mono" style="font-weight:600">' + escHtml(node.strategy || "balanced") + '</span> <span style="color:var(--text-3); font-size:12.5px">picks among ' + kids.length + ':</span></div>';
      for(var i = 0; i < kids.length; i++) html += renderTreeNode(kids[i], depth + 1);
      return html;
    }
    return '<div style="margin-left:' + pad + 'px; padding:2px 0">&#8627; provider <b style="color:var(--text)">' + escHtml(node.provider || "?") + '</b>' + (node.model ? ' <span class="mono" style="color:var(--text-2)">' + escHtml(node.model) + '</span>' : '') + '</div>';
  }
  function renderStrategyTrees(d){
    var body = $("#stratTreeBody"); if(!body) return;
    var last = $("#stratTreeLast");
    var trees = [];
    if(d.strategy_tree) trees.push({label: "Every chain", node: d.strategy_tree});
    var perChain = d.strategy_trees || {};
    Object.keys(perChain).sort().forEach(function(model){
      trees.push({label: "Chain " + model, node: perChain[model]});
    });
    if(!trees.length){
      body.innerHTML = 'No strategy tree configured — chains use the flat strategy.';
      if(last) last.textContent = "No request served through a tree yet.";
      return;
    }
    var html = "";
    trees.forEach(function(t){
      html += '<p style="margin:0 0 4px; font-size:13px; color:var(--text-2)">' + escHtml(t.label) + '</p>' + renderTreeNode(t.node, 0);
    });
    body.innerHTML = html;
    if(last){
      if(d.last_tree_path && d.last_tree_path.length){
        last.innerHTML = 'Last request served through a tree: <span class="mono">' + d.last_tree_path.map(escHtml).join(' &rarr; ') + '</span>' +
          (d.last && d.last.provider ? ' · provider <b style="color:var(--text)">' + escHtml(d.last.provider) + '</b>' : '');
      } else if(d.last && d.last.provider){
        last.textContent = "Last request was served by " + d.last.provider + " without a tree (no tree applies to its chain, or its provider is named by no leaf).";
      } else {
        last.textContent = "No request served through a tree yet.";
      }
    }
  }
  function loadStrategies(){
    fetch("/dashboard/strategies").then(function(r){ return r.json(); }).then(function(d){
      renderStrategies(d);
      renderLiveStrategy(d);
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  /* The Live routing card's strategy line shares the same feed, so
     it always shows the strategy of the last real request (or the
     global one before any request), never a hard-coded value. */
  function renderLiveStrategy(d){
    var line = $("#liveStrategyLine"); if(!line || !d) return;
    var list = Array.isArray(d.strategies) ? d.strategies : [];
    liveStrategyName = stratName(list, d.last ? d.last.strategy : (d.global_strategy || "balanced"));
    renderOverviewCards();
    if(d.last){
      line.innerHTML = 'Strategy: <b style="color:var(--text)">' + escHtml(stratName(list, d.last.strategy)) + '</b>' +
        ' · model <span class="mono">' + escHtml(d.last.model || "—") + '</span>' +
        (d.last.provider ? ' → <b style="color:var(--text)">' + escHtml(d.last.provider) + '</b>' : '');
    } else {
      line.innerHTML = 'Strategy: <b style="color:var(--text)">' + escHtml(stratName(list, d.global_strategy || "balanced")) + '</b> <span style="color:var(--text-3)">(global — no request yet)</span>';
    }
  }
  function loadLiveStrategy(){
    fetch("/dashboard/strategies").then(function(r){ return r.json(); }).then(function(d){
      renderLiveStrategy(d);
    }).catch(function(){ /* "checking…" must not stick forever: say the feed did not answer */
      var line = $("#liveStrategyLine");
      if(line) line.textContent = "Strategy: unavailable — the router feed could not be reached.";
    });
  }
  var stratBtn = $("#stratRefreshBtn");
  if(stratBtn){ stratBtn.addEventListener("click", loadStrategies); }
  /* Refresh while the section is open, so a request served a moment
     ago shows up as the last live strategy without reopening. */
  setInterval(function(){
    var v = $("#view-strategies");
    if(v && v.classList.contains("on")) loadStrategies();
  }, 5000);
  var globalSel = $("#globalStrategySel");
  if(globalSel){
    globalSel.addEventListener("change", function(){
      saveStrategies({global_strategy: globalSel.value});
    });
  }

  /* ---------- Cooldown: live mode + cooling targets ---------- */
  /* Everything comes from GET /dashboard/cooldown — the real mode
     (global + per-chain) and every provider currently cooling, with
     the whole seconds left on each cooldown. No mode or target is
     hard-coded here. Before the feed answers, the mode picker stays
     empty and the cooling card keeps its honest "no targets
     cooling" text. */
  function coolModeName(list, id){
    var m = (list || []).filter(function(x){ return x.id === id; })[0];
    return m ? m.name : id;
  }
  /* Human label for a breaker trip reason slug (the taxonomy
     reason from the live feed). Unknown slugs are shown as-is —
     never guessed at. */
  function breakerReasonLabel(slug){
    var labels = {
      upstream_error: "an upstream 5xx error",
      timeout: "a timeout (408)",
      transport_error: "a transport failure",
      overloaded: "overload (529)",
      rate_limited: "rate limiting (429)",
      quota_exhausted: "quota exhaustion (402)",
      empty_stream: "an empty stream",
      invalid_response: "a malformed upstream response",
      model_not_found: "a missing model",
      not_found: "a missing endpoint",
      request_invalid: "an invalid request (400/422)",
      auth_failed: "an auth failure (401)",
      forbidden: "a forbidden request (403)"
    };
    return labels[slug] || slug || "an unknown failure";
  }
  function buildCooldownOptions(sel, list, current, inherit){
    if(!sel) return;
    sel.innerHTML = "";
    if(inherit){
      var inh = document.createElement("option");
      inh.value = ""; inh.textContent = "Inherit global";
      sel.appendChild(inh);
    }
    (list || []).forEach(function(m){
      var o = document.createElement("option");
      o.value = m.id; o.textContent = m.name;
      sel.appendChild(o);
    });
    sel.value = current || "";
  }
  function renderCooldown(d){
    if(!d) return;
    var list = Array.isArray(d.modes) ? d.modes : [];
    var globalSel = $("#globalCooldownSel");
    buildCooldownOptions(globalSel, list, d.mode || "hard", false);
    var rule = $("#globalCooldownRule");
    if(rule){
      var m = list.filter(function(x){ return x.id === (d.mode || "hard"); })[0];
      rule.textContent = m ? m.rule : "How a cooling target is treated.";
    }
    var persisted = $("#coolPersisted");
    if(persisted) persisted.textContent = d.persisted ? "Saved to the config file" : "Runtime only — a restart restores the config file";
    /* Circuit breaker: live per-provider state from the same feed.
       The rule line comes from the server (d.breaker_rule), never
       hard-coded here; the ignored-4xx total is summed from the
       live per-provider counters, so it is 0 — not a claim —
       until a 4xx actually happens. */
    var breakers = Array.isArray(d.breakers) ? d.breakers : [];
    var ignoredTotal = 0;
    breakers.forEach(function(b){ ignoredTotal += b.ignored_4xx || 0; });
    var brRule = $("#coolBreakerRule");
    if(brRule){
      var ruleText = d.breaker_rule || "The breaker trips only on 408, 5xx and transport failures — 4xx (400/401/403/422) never trips it.";
      brRule.textContent = ruleText + " " + fmtNum(ignoredTotal) + " 4xx failure" + (ignoredTotal === 1 ? "" : "s") + " ignored by the breaker so far.";
    }
    var br = $("#coolBreakers");
    if(br){
      if(!breakers.length){
        br.innerHTML = '<p style="color:var(--text-2)">No breaker state yet — providers appear here once known.</p>';
      } else {
        br.innerHTML = breakers.map(function(b){
          var chip = b.open
            ? '<span class="status-chip" style="color:var(--red); background:var(--red-bg)"><span class="dot red"></span> Open</span>'
            : '<span class="status-chip ok"><span class="dot green"></span> Closed</span>';
          var why;
          if(b.open){
            why = "Tripped by " + breakerReasonLabel(b.last_reason) + (b.remaining_seconds ? " — reopens in " + fmtNum(b.remaining_seconds) + "s" : "") + ".";
          } else if(b.last_reason){
            why = "Last breaker-counted failure: " + breakerReasonLabel(b.last_reason) + ".";
          } else {
            why = "No breaker-counted failure yet.";
          }
          if(b.ignored_4xx){
            why += " " + fmtNum(b.ignored_4xx) + " 4xx failure" + (b.ignored_4xx === 1 ? "" : "s") + " never tripped it.";
          }
          return '<div style="display:flex; align-items:center; gap:10px; flex-wrap:wrap; margin-bottom:8px">' +
            chip +
            '<b style="font-size:14px">' + escHtml(b.name || b.provider || "") + '</b>' +
            '<span class="mono" style="font-size:12.5px; color:var(--text-2)">' + fmtNum(b.consecutive_failures) + '/' + fmtNum(b.threshold) + ' consecutive failures</span></div>' +
            '<p style="margin:0 0 10px; font-size:13px; color:var(--text-2)">' + escHtml(why) + '</p>';
        }).join("");
      }
    }
    var now = $("#coolNow");
    if(now){
      var cooling = Array.isArray(d.cooling) ? d.cooling : [];
      if(!cooling.length){
        now.innerHTML = '<p style="color:var(--text-2)">No targets cooling — failed targets appear here with time left.</p>';
      } else {
        now.innerHTML = cooling.map(function(c){
          var what = c.demoted
            ? 'Demoted to the end of the order — still tried once'
            : 'Skipped until its cooldown ends';
          return '<div style="display:flex; align-items:center; gap:10px; flex-wrap:wrap; margin-bottom:8px">' +
            '<span class="status-chip warn"><span class="dot amber"></span> ' + escHtml(c.mode || "") + '</span>' +
            '<b style="font-size:14px">' + escHtml(c.name || c.provider || "") + '</b>' +
            '<span class="mono" style="font-size:12.5px; color:var(--text-2)">' + fmtNum(c.remaining_seconds) + 's left' + (c.failures ? ' · ' + fmtNum(c.failures) + ' consecutive failure' + (c.failures === 1 ? '' : 's') : '') + '</span></div>' +
            '<p style="margin:0 0 10px; font-size:13px; color:var(--text-2)">' + what + '.</p>';
        }).join("");
      }
    }
    var chains = Array.isArray(d.chains) ? d.chains : [];
    var body = $("#coolChainBody"); if(body) body.innerHTML = "";
    chains.forEach(function(c){
      var tr = document.createElement("tr");
      var sel = document.createElement("select");
      sel.className = "sel";
      sel.setAttribute("aria-label", "Cooldown mode for chain " + c.model);
      buildCooldownOptions(sel, list, c.mode || "", true);
      sel.addEventListener("change", function(){
        var update = {chain_cooldown_modes: {}};
        update.chain_cooldown_modes[c.model] = sel.value;
        saveCooldown(update);
      });
      var tdModel = document.createElement("td");
      tdModel.innerHTML = '<span class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(c.model) + '</span>';
      var tdSel = document.createElement("td");
      tdSel.appendChild(sel);
      var tdEff = document.createElement("td");
      tdEff.innerHTML = '<b>' + escHtml(coolModeName(list, c.effective_mode)) + '</b>' +
        (c.mode ? '' : ' <span style="font-size:12px; color:var(--text-3)">(inherited)</span>');
      tr.appendChild(tdModel); tr.appendChild(tdSel); tr.appendChild(tdEff);
      if(body) body.appendChild(tr);
    });
    var empty = $("#coolChainEmpty");
    if(empty) empty.style.display = chains.length ? "none" : "block";
    var meta = $("#coolMeta");
    if(meta) meta.textContent = chains.length ? chains.length + " chain" + (chains.length === 1 ? "" : "s") : "No chains yet";
  }
  function saveCooldown(update){
    var cdHeaders = adminHeaders();
    if(!cdHeaders) return Promise.resolve(null);
    return fetch("/dashboard/cooldown", {
      method: "POST",
      headers: cdHeaders,
      body: JSON.stringify(update)
    }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(d){
      renderCooldown(d);
      toast("Cooldown mode saved" + (d && d.persisted ? "" : " for this run only"));
    }).catch(function(){
      toast("Could not save the cooldown mode — the picker is back to the live value");
      loadCooldown();
    });
  }
  function loadCooldown(){
    fetch("/dashboard/cooldown").then(function(r){ return r.json(); }).then(function(d){
      renderCooldown(d);
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  var coolBtn = $("#coolRefreshBtn");
  if(coolBtn){ coolBtn.addEventListener("click", loadCooldown); }
  /* Refresh while the section is open, so a cooling target's
     remaining seconds count down without reopening. */
  setInterval(function(){
    var v = $("#view-cooldown");
    if(v && v.classList.contains("on")) loadCooldown();
  }, 5000);
  var globalCoolSel = $("#globalCooldownSel");
  if(globalCoolSel){
    globalCoolSel.addEventListener("change", function(){
      saveCooldown({cooldown_mode: globalCoolSel.value});
    });
  }

  /* ---------- Slice 3 live-feed refresh ---------- */
  /* Refresh the Overview / Models / Logs / Costs / Keys feeds while
     their section is open, so a request served a moment ago shows
     up without reopening the page — same 5 s pattern as the other
     live sections. */
  setInterval(function(){
    if(document.hidden) return;
    var ov = $("#view-overview");
    if(ov && ov.classList.contains("on")){ loadOverview(); loadRecent(); loadLiveStrategy(); }
    var mo = $("#view-models");
    if(mo && mo.classList.contains("on")){ loadModels(); loadReadiness(); }
    var lg = $("#view-logs");
    if(lg && lg.classList.contains("on")) loadLogs();
    var us = $("#view-costs");
    if(us && us.classList.contains("on")) loadUsage();
    var ky = $("#view-keys");
    if(ky && ky.classList.contains("on")) loadRouterKeys();
  }, 5000);


  /* ---------- A12-S3 evaluation suites, comparison, scorecard, trends ----------
     Every number below is rendered from a real feed: GET /api/eval/suites,
     /api/eval/comparisons, /api/eval/trends/models and
     /api/eval/trends/cost. Honesty rules encoded here, not just in the
     copy:
       - an absent measurement renders "—", never 0;
       - an empty list renders its empty state, never a zero-filled row;
       - a cost is "$unknown" when the run was unpriced, "—" when absent. */
  /* A12-S3-PURE-START */
  function a12FmtPct(v){
    if(v === null || v === undefined || isNaN(Number(v))) return "—";
    return (Number(v) * 100).toFixed(1) + "%";
  }
  function a12FmtUSD(v){
    if(v === null || v === undefined || isNaN(Number(v))) return "—";
    var n = Number(v);
    if(n === 0) return "$0";
    return "$" + n.toFixed(n < 0.01 ? 6 : 4);
  }
  function a12FmtMs(v){
    if(v === null || v === undefined) return "—";
    return fmtNum(v) + "ms";
  }
  function a12FmtWhen(v){
    if(!v) return "—";
    var d = new Date(v);
    if(isNaN(d.getTime())) return "—";
    return d.toISOString().replace("T", " ").replace(/\.\d+Z$/, "Z");
  }
  function a12Pill(text, kind){
    return '<span class="pill ' + escHtml(kind) + '">' + escHtml(text) + '</span>';
  }
  function a12DirectionPill(dir){
    if(dir === "up") return a12Pill("up", "up");
    if(dir === "down") return a12Pill("down", "down");
    if(dir === "flat") return a12Pill("flat", "flat");
    return a12Pill("unknown — one run is a measurement", "flat");
  }
  function a12SetState(keyCard, errCard, errText, message){
    if(keyCard) keyCard.style.display = (message === "needs-key") ? "block" : "none";
    if(errCard){
      if(message && message !== "needs-key" && message !== "ok"){
        errCard.style.display = "block";
        if(errText) errText.textContent = message;
      } else {
        errCard.style.display = "none";
      }
    }
  }
  function a12RenderSuites(payload){
    var body = $("#evalSuitesBody");
    var empty = $("#evalSuitesEmpty");
    var meta = $("#evalSuitesMeta");
    var suites = (payload && payload.suites) || [];
    if(body){
      body.innerHTML = "";
      suites.forEach(function(su){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(su.id) + '</td>' +
          '<td>' + escHtml(su.name || "") + '</td>' +
          '<td class="num mono">' + fmtNum(su.case_count || 0) + '</td>' +
          '<td>' + (su.builtin ? "yes" : "no") + '</td>' +
          '<td class="mono" style="font-size:12px">' + ((su.used_by_schedules || []).map(escHtml).join(", ") || "—") + '</td>';
        body.appendChild(tr);
      });
    }
    if(empty) empty.style.display = suites.length === 0 ? "block" : "none";
    if(meta) meta.textContent = suites.length === 0 ? "No suites" : fmtNum(suites.length) + " suites · " + ((payload && payload.strategies) || []).join(" / ");
    /* Cases of the first suite, so the scoring strategies are visible. */
    var detail = $("#evalSuiteCases");
    if(detail){
      var first = suites[0];
      if(!first || !first.cases || first.cases.length === 0){
        detail.style.display = "none";
        detail.innerHTML = "";
      } else {
        detail.style.display = "block";
        detail.innerHTML = '<div style="color:var(--text-2); margin-bottom:6px">Cases of <span class="mono">' + escHtml(first.id) + '</span></div>' +
          first.cases.map(function(c){
            var expectation = c.strategy === "exact" ? (c.expect_exact || "") :
              (c.strategy === "regex" ? (c.expect_regex || "") : (c.expect_contains || []).join(" + "));
            return '<div style="display:flex; gap:10px; padding:5px 0; border-bottom:1px solid var(--ring)">' +
              '<span class="mono" style="flex:1 1 40%">' + escHtml(c.id) + '</span>' +
              '<span style="flex:0 0 90px" class="mono">' + escHtml(c.strategy || "contains") + '</span>' +
              '<span style="flex:1 1 40%; color:var(--text-2)" class="mono">' + escHtml(expectation) + '</span>' +
              '<span class="mono" style="flex:0 0 80px; text-align:right">' + fmtNum(c.max_latency_ms || 0) + 'ms</span>' +
              '</div>';
          }).join("");
      }
    }
  }
  function a12RenderCompare(list){
    var host = $("#evalCompareList");
    var empty = $("#evalCompareEmpty");
    var meta = $("#evalCompareMeta");
    var items = Array.isArray(list) ? list : [];
    if(host){
      host.innerHTML = "";
      items.forEach(function(cmp){
        var card = cmp.scorecard || {};
        var models = card.models || [];
        var div = document.createElement("div");
        div.style.cssText = "padding:10px 0; border-bottom:1px solid var(--ring)";
        var head = '<div style="display:flex; gap:10px; align-items:center; margin-bottom:6px">' +
          '<span class="mono">' + escHtml(cmp.id) + '</span>' +
          '<span>' + escHtml(cmp.name || "comparison") + '</span>' +
          a12Pill(cmp.status, cmp.status === "completed" ? "up" : (cmp.status === "failed" ? "down" : "flat")) +
          '<span class="sub mono">suite ' + escHtml(cmp.suite) + ' · ' + fmtNum(card.runs || 0) + ' run(s)</span>' +
          '</div>';
        if(models.length === 0){
          div.innerHTML = head + '<div style="color:var(--text-2); font-size:13px">No runs yet — this comparison is empty, not zero-scored.</div>';
          host.appendChild(div);
          return;
        }
        var rows = models.map(function(ms){
          return '<tr>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(ms.model) + '</td>' +
            '<td class="num mono">' + fmtNum(ms.runs) + '</td>' +
            '<td class="num mono">' + fmtNum(ms.completed_runs) + '</td>' +
            '<td class="num mono">' + a12FmtPct(ms.pass_rate) + '</td>' +
            '<td class="num mono">' + a12FmtMs(ms.avg_latency_ms) + '</td>' +
            '<td class="num mono">' + (ms.cost_usd === null ? "unknown" : a12FmtUSD(ms.cost_usd)) + '</td>' +
            '<td class="num mono">' + fmtNum(ms.unpriced_runs || 0) + '</td>' +
            '</tr>';
        }).join("");
        var cases = cmp.scorecard && cmp.scorecard.case_table ? cmp.scorecard.case_table : [];
        var caseRows = "";
        cases.forEach(function(tbl){
          (tbl.cases || []).forEach(function(cs){
            caseRows += '<tr>' +
              '<td class="mono" style="font-size:12px">' + escHtml(tbl.model) + '</td>' +
              '<td class="mono" style="font-size:12px">' + escHtml(cs.case_id) + '</td>' +
              '<td class="mono" style="font-size:12px">' + escHtml(cs.strategy || "") + '</td>' +
              '<td class="num mono">' + fmtNum(cs.passes) + '</td>' +
              '<td class="num mono">' + fmtNum(cs.failures) + '</td>' +
              '<td class="num mono">' + a12FmtMs(cs.avg_latency_ms) + '</td>' +
              '</tr>';
          });
        });
        div.innerHTML = head +
          '<table><thead><tr><th>Model</th><th class="num">Runs</th><th class="num">Scored</th><th class="num">Pass rate</th><th class="num">Avg latency</th><th class="num">Cost</th><th class="num">Unpriced</th></tr></thead><tbody>' + rows + '</tbody></table>' +
          (caseRows ? '<table style="margin-top:10px"><thead><tr><th>Model</th><th>Case</th><th>Strategy</th><th class="num">Passes</th><th class="num">Failures</th><th class="num">Avg</th></tr></thead><tbody>' + caseRows + '</tbody></table>' : '');
        host.appendChild(div);
      });
    }
    if(empty) empty.style.display = items.length === 0 ? "block" : "none";
    if(meta) meta.textContent = items.length === 0 ? "No comparisons" : fmtNum(items.length) + " comparison(s)";
  }
  function a12RenderModelTrends(trends){
    var body = $("#evalModelTrendBody");
    var empty = $("#evalModelTrendEmpty");
    var meta = $("#evalModelTrendMeta");
    var items = Array.isArray(trends) ? trends : [];
    if(body){
      body.innerHTML = "";
      items.forEach(function(mt){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px">' + escHtml(mt.model) + '</td>' +
          '<td class="num mono">' + fmtNum(mt.completed_runs || 0) + '</td>' +
          '<td class="num mono">' + a12FmtPct(mt.latest_pass_rate) + '</td>' +
          '<td class="num mono">' + a12FmtPct(mt.baseline_pass_rate) + '</td>' +
          '<td>' + a12DirectionPill(mt.direction) + '</td>';
        body.appendChild(tr);
      });
    }
    if(empty) empty.style.display = items.length === 0 ? "block" : "none";
    if(meta) meta.textContent = items.length === 0 ? "No scored runs" : fmtNum(items.length) + " model(s)";
  }
  function a12RenderCostTrend(ct){
    var body = $("#evalCostTrendBody");
    var empty = $("#evalCostTrendEmpty");
    var meta = $("#evalCostTrendMeta");
    var points = (ct && ct.points) || [];
    if(body){
      body.innerHTML = "";
      points.forEach(function(pt){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12px">' + escHtml(pt.run_id) + '</td>' +
          '<td class="mono" style="font-size:12px">' + escHtml(pt.model || "—") + '</td>' +
          '<td class="mono" style="font-size:12px">' + escHtml(pt.suite || "—") + '</td>' +
          '<td class="num mono">' + fmtNum(pt.prompt_tokens || 0) + '</td>' +
          '<td class="num mono">' + fmtNum(pt.completion_tokens || 0) + '</td>' +
          '<td class="num mono">' + a12FmtUSD(pt.cost_usd) + '</td>';
        body.appendChild(tr);
      });
    }
    if(empty) empty.style.display = points.length === 0 ? "block" : "none";
    if(meta){
      var parts = [fmtNum(points.length) + " priced run(s)"];
      if(ct && ct.unpriced_runs) parts.push(fmtNum(ct.unpriced_runs) + " unpriced (cost unknown)");
      if(ct && ct.total_cost_usd !== null && ct.total_cost_usd !== undefined) parts.push("total " + a12FmtUSD(ct.total_cost_usd));
      if(ct && ct.cost_per_run_usd !== null && ct.cost_per_run_usd !== undefined) parts.push("per run " + a12FmtUSD(ct.cost_per_run_usd));
      meta.textContent = parts.join(" · ");
    }
  }
  /* A12-S3-PURE-END */
  /* a12EvalLoadWith(opts) is the A12 suites/comparisons/trends loader
     core: it takes ready-made fetch options (undefined sends no key,
     {headers} sends the operator key read ONCE by the caller —
     adminHeaders clears the field, so a second read would find it
     empty). a12EvalLoad(useKey) stays as the keyed wrapper for
     callers outside the eval-schedules view. */
  function a12EvalLoadWith(opts){
    var keyCard = $("#evalSchedKeyCard");
    var errCard = $("#evalSchedErrorCard");
    var errText = $("#evalSchedError");
    var failed = [];
    function loadJSON(path, render){
      return fetch(path, opts).then(function(r){
        if(r.status === 401 || r.status === 403){
          a12SetState(keyCard, errCard, errText, "needs-key");
          throw new Error("auth");
        }
        if(!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      }).then(render).catch(function(e){
        if(e && e.message === "auth") return;
        failed.push(path);
        throw e;
      });
    }
    a12SetState(keyCard, errCard, errText, "ok");
    return Promise.all([
      loadJSON("/api/eval/suites", a12RenderSuites),
      loadJSON("/api/eval/comparisons?limit=20", a12RenderCompare),
      loadJSON("/api/eval/trends/models?limit=20", a12RenderModelTrends),
      loadJSON("/api/eval/trends/cost?limit=50", a12RenderCostTrend)
    ]).catch(function(){
      if(failed.length > 0){
        a12SetState(keyCard, errCard, errText, "Could not load " + failed.join(", ") + " — the feed did not answer. Nothing above is measured.");
      }
    });
  }
  function a12EvalLoad(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return;
    }
    return a12EvalLoadWith(headers ? {headers: headers} : undefined);
  }
  /* ---------- Guardrails ---------- */
  /* Last per-type toggle state from the feed (B3-17): the
     click handler computes the POSTed disabled_types list
     from this, never from the DOM. */
  var grTypes = [];
  function grSetToggle(id, on){
    var el = $(id);
    if(el) el.setAttribute("aria-checked", on ? "true" : "false");
  }
  function loadGuardrails(){
    fetch("/dashboard/guardrails").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var cfg = d.config || {};
      grSetToggle("#grTogglePII", !!cfg.block_pii);
      grSetToggle("#grToggleSecrets", !!cfg.block_secrets);
      grSetToggle("#grToggleInjection", !!cfg.block_injection);
      var c = $("#grChecked"); if(c) c.textContent = fmtNum(d.checked || 0);
      var rd = $("#grRedacted"); if(rd) rd.textContent = fmtNum(d.redacted || 0);
      var b = $("#grBlocked"); if(b) b.textContent = fmtNum(d.blocked || 0);
      /* Policy refusals (-32001) next to upstream failures (-32603 /
         own 4xx): two different answers, two live counts, so the
         view never mixes them up. */
      var pr = $("#grPolicyRefusals"); if(pr) pr.textContent = fmtNum(d.blocked || 0);
      var uf = $("#grUpstreamFailures"); if(uf) uf.textContent = fmtNum(d.upstream_failures || 0);
      /* Security refusals (CHECKLIST 246): client overrides and
         unknown guardrail names refused since start, by reason
         label — real counts, zero until one happens. */
      var sr = d.security_refusals || {};
      var sv = $("#grSecurityVertex"); if(sv) sv.textContent = fmtNum(sr["vertex-override"] || 0);
      var sg = $("#grSecurityGuardrail"); if(sg) sg.textContent = fmtNum(sr["unknown-guardrail"] || 0);
      /* Refusal chain (CHECKLIST 161): upstream content refusals
         and their outcomes, live from the engine. Before any
         refusal the card keeps its honest empty state. */
      var rcEl = $("#grRefusalChain");
      if(rcEl){
        var rc = d.refusal_chain || null;
        var refusals = rc ? Number(rc.refusals || 0) : 0;
        if(!rc || refusals === 0){
          rcEl.innerHTML = '<p style="color:var(--text-2); margin:0">No upstream content refusals yet.</p>';
        } else {
          var last = (rc.last_provider || rc.last_model)
            ? escHtml((rc.last_provider || "—") + " / " + (rc.last_model || "—")) + (rc.last_at ? " · " + escHtml(new Date(rc.last_at).toLocaleTimeString()) : "")
            : "—";
          rcEl.innerHTML =
            '<div class="score-row"><span class="t">Content refusals seen</span><span class="v">' + fmtNum(rc.refusals || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Served by a refusal-chain hop</span><span class="v">' + fmtNum(rc.served_via_refusal || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Honest refusals (chain exhausted, 403 / -32001)</span><span class="v">' + fmtNum(rc.exhausted || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent refusing target</span><span class="v" style="font-size:12.5px">' + last + '</span></div>';
        }
      }
      /* Failover cluster (CHECKLIST 243-244): pin escapes, tool
         replays suppressed, early refusals, named stream errors —
         live from the engine and the server, since start. */
      var foEl = $("#grFailover243");
      if(foEl){
        var fo = d.failover_243 || null;
        var escapes = fo ? Number(fo.pin_escapes || 0) : 0;
        var replays = fo ? Number(fo.tool_replays_suppressed || 0) : 0;
        var early = Number(d.early_refusals || 0);
        var named = Number(d.stream_errors_named || 0);
        if(escapes === 0 && replays === 0 && early === 0 && named === 0){
          foEl.innerHTML = '<p style="color:var(--text-2); margin:0">No pin escapes yet.</p>';
        } else {
          var lastPin = (fo && fo.last_pin) ? escHtml(fo.last_pin + " → " + (fo.last_escaped_to || "—")) + (fo.last_escape_at ? " · " + escHtml(new Date(fo.last_escape_at).toLocaleTimeString()) : "") : "—";
          foEl.innerHTML =
            '<div class="score-row"><span class="t">Pin escapes (pinned deployment failed, next target served)</span><span class="v">' + fmtNum(escapes) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent escape</span><span class="v" style="font-size:12.5px">' + lastPin + '</span></div>' +
            '<div class="score-row"><span class="t">Delivered tool calls suppressed on fallback (never replayed)</span><span class="v">' + fmtNum(replays) + '</span></div>' +
            '<div class="score-row"><span class="t">Keys refused before the body was read (over budget / over traffic)</span><span class="v">' + fmtNum(early) + '</span></div>' +
            '<div class="score-row"><span class="t">Stream errors that named their deployment</span><span class="v">' + fmtNum(named) + '</span></div>';
        }
      }
      /* Region-aware failover counts (CHECKLIST 257-258):
         cross-region / equivalent-model / self-hosted steps
         actually taken since start, live from the engine.
         Shared with the Live Routing card (see
         loadRegionFailover): the same feed, the same counts. */
      var frEl = $("#grFailover257");
      if(frEl){
        var fr = d.failover_257 || null;
        var cross = fr ? Number(fr.cross_region || 0) : 0;
        var equiv = fr ? Number(fr.equivalent_model || 0) : 0;
        var self = fr ? Number(fr.self_hosted || 0) : 0;
        if(cross === 0 && equiv === 0 && self === 0){
          frEl.innerHTML = '<p style="color:var(--text-2); margin:0">No region-aware failovers yet.</p>';
        } else {
          var lastStep = (fr && fr.last_step) ? escHtml(fr.last_step + (fr.last_provider ? " → " + fr.last_provider : "") + (fr.last_model ? " / " + fr.last_model : "")) + (fr.last_at ? " · " + escHtml(new Date(fr.last_at).toLocaleTimeString()) : "") : "—";
          frEl.innerHTML =
            '<div class="score-row"><span class="t">Same model, another region (cross-region failover)</span><span class="v">' + fmtNum(cross) + '</span></div>' +
            '<div class="score-row"><span class="t">Equivalent model from another provider</span><span class="v">' + fmtNum(equiv) + '</span></div>' +
            '<div class="score-row"><span class="t">Self-hosted open-weight model (last resort)</span><span class="v">' + fmtNum(self) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent region step</span><span class="v" style="font-size:12.5px">' + lastStep + '</span></div>';
        }
      }
      /* Per-key guardrail scoping (CHECKLIST 277 (d)): which
         keys run only their listed guardrails, with real counts.
         The keys feed already publishes id + name, so the rows
         here name the same keys — never a hash or a raw key. */
      var ksEl = $("#grKeyScoping");
      if(ksEl){
        var ks = d.key_scoping || null;
        var scoped = ks ? Number(ks.scoped_keys || 0) : 0;
        var total = ks ? Number(ks.total_keys || 0) : 0;
        var evals = ks ? Number(ks.scoped_evals || 0) : 0;
        if(!ks || scoped === 0){
          ksEl.innerHTML = '<p style="color:var(--text-2); margin:0">No key scopes a list — every key runs global config.</p>';
        } else {
          var rows = (ks.keys || []).map(function(k){
            var names = (k.guardrails || []).map(function(g){ return escHtml(g); }).join(", ");
            return '<div class="score-row"><span class="t">' + escHtml(k.name || k.id || "") + ' <span class="mono">' + escHtml(k.id || "") + '</span></span><span class="v" style="font-size:12.5px">' + names + '</span></div>';
          }).join("");
          ksEl.innerHTML =
            '<div class="score-row"><span class="t">Keys running only their listed guardrails</span><span class="v">' + fmtNum(scoped) + ' of ' + fmtNum(total) + '</span></div>' +
            '<div class="score-row"><span class="t">Request-stage evaluations under a scope (since start)</span><span class="v">' + fmtNum(evals) + '</span></div>' + rows;
        }
      }
      /* Live Routing card counts (CHECKLIST 258): the same
         failover_257 block, one line, refreshed with the live
         feed — the Live view shows the counts, not just the
         Settings → Security. */
      var liveFr = $("#liveRegionFailover");
      if(liveFr){
        var fr2 = d.failover_257 || null;
        var cross2 = fr2 ? Number(fr2.cross_region || 0) : 0;
        var equiv2 = fr2 ? Number(fr2.equivalent_model || 0) : 0;
        var self2 = fr2 ? Number(fr2.self_hosted || 0) : 0;
        if(cross2 === 0 && equiv2 === 0 && self2 === 0){
          liveFr.textContent = "No region-aware failovers yet.";
        } else {
          liveFr.textContent = cross2 + " cross-region · " + equiv2 + " equivalent-model · " + self2 + " self-hosted";
        }
      }
      /* Async guardrails (CHECKLIST 185): per-guardrail mode and
         verdict counts, live from the store. An entry with no
         checker (config without a registered endpoint) is shown
         as such — never as a working guardrail. */
      var ag = $("#grAsync");
      if(ag){
        var asyncList = d.async || [];
        if(asyncList.length === 0){
          ag.innerHTML = '<p style="color:var(--text-2); margin:0">No async guardrails configured.</p>';
        } else {
          ag.innerHTML = asyncList.map(function(a){
            var mode = escHtml(a.mode || "sync");
            var checker = a.has_checker ? "checker: yes" : "checker: MISSING";
            var head = '<div class="score-row"><span class="t"><b style="color:var(--text)">' + escHtml(a.name || "") + '</b> <span class="mono">' + escHtml(a.kind || "") + '</span> · ' + mode + ' · <span class="mono">' + escHtml(a.endpoint || "—") + '</span> · ' + checker + '</span></div>';
            return head +
              '<div class="score-row"><span class="t">Allowed</span><span class="v">' + fmtNum(a.allowed || 0) + '</span></div>' +
              '<div class="score-row"><span class="t">Blocked — stream cut after start</span><span class="v">' + fmtNum(a.blocked_after_start || 0) + '</span></div>' +
              '<div class="score-row"><span class="t">Blocked — response withheld before delivery</span><span class="v">' + fmtNum(a.blocked_before_delivery || 0) + '</span></div>' +
              '<div class="score-row"><span class="t">Blocked — too late (already delivered)</span><span class="v">' + fmtNum(a.blocked_after_delivery || 0) + '</span></div>' +
              '<div class="score-row"><span class="t">Checker errors (failed open)</span><span class="v">' + fmtNum(a.errors || 0) + '</span></div>';
          }).join("");
        }
      }
      var atb = $("#grAsyncEvents");
      var aempty = $("#grAsyncEventsEmpty");
      var asyncEvents = (d.async_events || []).slice().reverse();
      if(atb){
        if(asyncEvents.length === 0){
          atb.innerHTML = "";
          if(aempty) aempty.style.display = "";
        } else {
          if(aempty) aempty.style.display = "none";
          atb.innerHTML = asyncEvents.map(function(ev){
            var when = ev.at ? new Date(ev.at).toLocaleTimeString() : "—";
            var verdict;
            switch(ev.outcome){
              case "allowed": verdict = "Allowed"; break;
              case "blocked_after_start": verdict = "Blocked — stream cut"; break;
              case "blocked_before_delivery": verdict = "Blocked — withheld"; break;
              case "blocked_after_delivery": verdict = "Blocked — too late"; break;
              case "error": verdict = "Checker error (fail-open)"; break;
              default: verdict = escHtml(ev.outcome || "—");
            }
            return '<tr><td class="mono">' + escHtml(when) + '</td><td>' + escHtml(ev.name || "") + '</td><td>' + escHtml(ev.kind || "") + '</td><td>' + escHtml(ev.surface || "—") + '</td><td>' + verdict + '</td><td class="mono">' + fmtNum(ev.latency_ms || 0) + ' ms</td></tr>';
          }).join("");
        }
      }
      /* Async verdicts by surface (CHECKLIST 203): how many of the
         recent async verdicts ran on the /v1/messages relay path
         (surface "messages") vs the chat path ("chat") — live from
         the same feed, never a static claim. */
      var snote = $("#grAsyncSurfaceNote");
      if(snote){
        var msgCount = asyncEvents.filter(function(ev){ return ev.surface === "messages"; }).length;
        if(asyncEvents.length === 0){
          snote.innerHTML = '<p style="color:var(--text-2); margin:0">No relay-path verdicts yet.</p>';
        } else if(msgCount === 0){
          snote.innerHTML = '<p style="color:var(--text-2); margin:0">0 of ' + asyncEvents.length + ' recent verdicts ran on the relay path.</p>';
        } else {
          snote.innerHTML = '<p style="color:var(--text-2); margin:0">' + msgCount + ' of the ' + asyncEvents.length + ' recent verdicts ran on the relay path.</p>';
        }
      }
      var ev = $("#grEvaluations");
      if(ev){
        var evals = d.evaluations || [];
        if(evals.length === 0){
          ev.innerHTML = '<p style="color:var(--text-2); margin:0">No guardrail evaluations yet.</p>';
        } else {
          ev.innerHTML = evals.map(function(e){
            return '<div class="score-row"><span class="t">' + escHtml(e.phase || "") + ' · ' + escHtml(e.action || "") + '</span><span class="v">' + fmtNum(e.count || 0) + '</span></div>';
          }).join("");
        }
      }
      var bk = $("#grByKind");
      if(bk){
        var kinds = d.by_kind || {};
        var keys = Object.keys(kinds).sort();
        if(keys.length === 0){
          bk.innerHTML = '<p style="color:var(--text-2); margin:0">No redactions yet.</p>';
        } else {
          bk.innerHTML = keys.map(function(k){
            return '<div class="score-row"><span class="t">' + escHtml(k) + '</span><span class="v">' + fmtNum(kinds[k]) + '</span></div>';
          }).join("");
        }
      }
      /* Detection types (B3-17 dashboard half): one switch per
         built-in pattern label, from the feed's types list — never
         a hard-coded list. A type switched off keeps its
         historical total in "Detections by type" (marked off) and
         stops being detected going forward. */
      var gt = $("#grTypes");
      if(gt){
        var types = d.types || [];
        grTypes = types;
        if(types.length === 0){
          gt.innerHTML = '<p style="color:var(--text-2); margin:0">No detection types reported yet.</p>';
        } else {
          var tKindOrder = {pii: 0, secret: 1, injection: 2, custom: 3};
          var tGroups = {};
          types.forEach(function(t){ var k = t.kind || "custom"; (tGroups[k] = tGroups[k] || []).push(t); });
          var tKeys = Object.keys(tGroups).sort(function(a, b){
            var oa = (tKindOrder[a] == null ? 9 : tKindOrder[a]);
            var ob = (tKindOrder[b] == null ? 9 : tKindOrder[b]);
            return oa - ob;
          });
          gt.innerHTML = tKeys.map(function(k){
            var rows = tGroups[k].map(function(t){
              return '<div class="score-row"><span class="t">' + escHtml(t.pattern) + ' <span class="mono" style="color:var(--text-3)">' + escHtml(k) + '</span></span><span class="v"><button class="switch" role="switch" aria-checked="' + (t.enabled ? "true" : "false") + '" aria-label="Toggle detection type ' + escHtml(t.pattern) + '" data-pattern="' + escHtml(t.pattern) + '"></button></span></div>';
            }).join("");
            return '<div style="font-size:12.5px; color:var(--text-3); text-transform:uppercase; letter-spacing:.04em; margin:8px 0 2px">' + escHtml(k) + '</div>' + rows;
          }).join("");
        }
      }
      /* Detections by type (B3-25): per-pattern totals — the same
         detections ByKind rolls up, split by pattern label
         (email, openai-key, custom:foo, ...). Kind comes from the
         feed's types list (built-ins); custom: labels have no
         types entry and read as "custom". A disabled type keeps
         its historical total and reads "off" — its findings are
         dropped going forward, so the total can only stay flat. */
      var bpt = $("#grByPattern");
      if(bpt){
        var pats = d.by_pattern || {};
        var pkeys = Object.keys(pats);
        if(pkeys.length === 0){
          bpt.innerHTML = '<p style="color:var(--text-2); margin:0">No detections yet.</p>';
        } else {
          var kindOf = {};
          var enabledOf = {};
          (d.types || []).forEach(function(t){ kindOf[t.pattern] = t.kind; enabledOf[t.pattern] = !!t.enabled; });
          var kindOrder = {pii: 0, secret: 1, injection: 2, custom: 3};
          var groups = {};
          pkeys.forEach(function(p){
            var k = kindOf[p] || "custom";
            (groups[k] = groups[k] || []).push(p);
          });
          var gkeys = Object.keys(groups).sort(function(a, b){
            var oa = (kindOrder[a] == null ? 9 : kindOrder[a]);
            var ob = (kindOrder[b] == null ? 9 : kindOrder[b]);
            return oa - ob;
          });
          bpt.innerHTML = gkeys.map(function(k){
            var rows = groups[k].sort(function(a, b){ return (pats[b] || 0) - (pats[a] || 0); }).map(function(p){
              var off = (p in enabledOf && !enabledOf[p]) ? ' <span style="color:var(--text-3)">· off</span>' : "";
              return '<div class="score-row"><span class="t">' + escHtml(p) + off + '</span><span class="v">' + fmtNum(pats[p] || 0) + '</span></div>';
            }).join("");
            return '<div style="font-size:12.5px; color:var(--text-3); text-transform:uppercase; letter-spacing:.04em; margin:8px 0 2px">' + escHtml(k) + '</div>' + rows;
          }).join("");
        }
      }
      var tb = $("#grEvents");
      var empty = $("#grEventsEmpty");
      var events = (d.events || []).slice().reverse();
      if(tb){
        if(events.length === 0){
          tb.innerHTML = "";
          if(empty) empty.style.display = "";
        } else {
          if(empty) empty.style.display = "none";
          tb.innerHTML = events.map(function(ev){
            var when = ev.at ? new Date(ev.at).toLocaleTimeString() : "—";
            var outcome = ev.blocked
              ? '<span class="status-chip warn"><span class="dot"></span>Blocked</span>'
              : '<span class="status-chip ok"><span class="dot"></span>Redacted in logs</span>';
            /* A blocked event is a policy refusal: HTTP 403, code
               -32001. A redacted-only event is not a refusal at
               all, so its code reads "—" — never -32001, and never
               an upstream code either. */
            var code = ev.blocked ? '<span class="mono">-32001</span>' : "—";
            return '<tr><td class="mono">' + escHtml(when) + '</td><td>' + escHtml(ev.kind || "") + '</td><td>' + escHtml(ev.pattern || "") + '</td><td>' + escHtml(ev.source || "") + '</td><td>' + outcome + '</td><td>' + code + '</td><td class="mono" style="white-space:normal; word-break:break-word">' + escHtml(ev.preview || "") + '</td></tr>';
          }).join("");
        }
      }
    }).catch(function(){ /* leave the honest empty state / last values */ });
  }
  function grPostConfig(){
    var cfg = {
      block_pii: $("#grTogglePII") ? $("#grTogglePII").getAttribute("aria-checked") === "true" : false,
      block_secrets: $("#grToggleSecrets") ? $("#grToggleSecrets").getAttribute("aria-checked") === "true" : false,
      block_injection: $("#grToggleInjection") ? $("#grToggleInjection").getAttribute("aria-checked") === "true" : false
    };
    var grHeaders = adminHeaders();
    if(!grHeaders){ loadGuardrails(); /* re-render the live state; the toggle flip is undone */ return; }
    fetch("/dashboard/guardrails", {method: "POST", headers: grHeaders, body: JSON.stringify(cfg)})
      .then(function(r){ return r.json(); }).then(function(d){ if(d) loadGuardrails(); })
      .catch(function(){ loadGuardrails(); /* re-render the live state on failure */ });
  }
  /* Per-type toggle (B3-17): POST the full disabled list — the
     handler decodes into the current config, so sending only
     disabled_types leaves block_pii / block_secrets /
     block_injection / external untouched. The list is computed
     from the last feed state, with the clicked type flipped. */
  function grPostTypeToggle(pattern){
    var disabled = [];
    grTypes.forEach(function(t){
      var off = !t.enabled;
      if(t.pattern === pattern) off = !off;
      if(off) disabled.push(t.pattern);
    });
    var grHeaders = adminHeaders();
    if(!grHeaders){ loadGuardrails(); /* re-render the live state; the toggle flip is undone */ return; }
    fetch("/dashboard/guardrails", {method: "POST", headers: grHeaders, body: JSON.stringify({disabled_types: disabled})})
      .then(function(r){ return r.json(); }).then(function(d){ if(d) loadGuardrails(); })
      .catch(function(){ loadGuardrails(); /* re-render the live state on failure */ });
  }
  [["#grTogglePII", "grTogglePII"], ["#grToggleSecrets", "grToggleSecrets"], ["#grToggleInjection", "grToggleInjection"]].forEach(function(pair){
    var el = $(pair[0]);
    if(el){ el.addEventListener("click", function(){
      el.setAttribute("aria-checked", el.getAttribute("aria-checked") === "true" ? "false" : "true");
      grPostConfig();
    }); }
  });
  /* The per-type switches are rendered fresh on every feed load,
     so one delegated listener on the container covers them all. */
  var grTypesEl = $("#grTypes");
  if(grTypesEl){ grTypesEl.addEventListener("click", function(ev){
    var btn = ev.target && ev.target.closest ? ev.target.closest("button.switch") : null;
    if(!btn) return;
    var pattern = btn.getAttribute("data-pattern");
    if(!pattern) return;
    /* Flip the switch at once, like the three blocking toggles
       above; the POST re-renders the live state either way. */
    btn.setAttribute("aria-checked", btn.getAttribute("aria-checked") === "true" ? "false" : "true");
    grPostTypeToggle(pattern);
  }); }
  var grBtn = $("#guardrailsRefreshBtn");
  if(grBtn){ grBtn.addEventListener("click", loadGuardrails); }
  /* Refresh while the section is open, so a redaction from live
     traffic shows up without reopening the page. */
  setInterval(function(){
    var v = $("#view-settings");
    if(v && v.classList.contains("on")) loadGuardrails();
  }, 5000);

  /* ---------- A9.1.1 Guardrails (dedicated P3-D view) ----------
     Reads the same live feed the Settings → Security section reads
     (GET /dashboard/guardrails): blocking config, redaction counts,
     the refusal chain, failover accounts, per-key scoping and the
     async guardrails. Every figure is a value the server returned;
     an empty feed keeps an honest empty state, never a fake zero. */
  function gvLoadGuardrails(useKey){
    var headers = useKey ? adminHeaders() : adminGetHeaders();
    if(useKey && !headers) return; /* adminHeaders already toasted */
    var opts = headers ? {headers: headers} : undefined;
    fetch("/dashboard/guardrails", opts).then(function(r){
      if(r.status === 401 || r.status === 403){
        var kc = $("#gvGuardrailsKeyCard"); if(kc) kc.style.display = "block";
        throw new Error("needs-key");
      }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      if(!d) return;
      var kc = $("#gvGuardrailsKeyCard"); if(kc) kc.style.display = "none";
      var ec = $("#gvGuardrailsErrorCard"); if(ec) ec.style.display = "none";
      var cfg = d.config || {};
      var c = $("#gvGrChecked"); if(c) c.textContent = fmtNum(d.checked || 0);
      var rd = $("#gvGrRedacted"); if(rd) rd.textContent = fmtNum(d.redacted || 0);
      var b = $("#gvGrBlocked"); if(b) b.textContent = fmtNum(d.blocked || 0);
      var pr = $("#gvGrPolicyRefusals"); if(pr) pr.textContent = fmtNum(d.blocked || 0);
      var uf = $("#gvGrUpstreamFailures"); if(uf) uf.textContent = fmtNum(d.upstream_failures || 0);
      var sr = d.security_refusals || {};
      var sv = $("#gvGrSecurityVertex"); if(sv) sv.textContent = fmtNum(sr["vertex-override"] || 0);
      var sg = $("#gvGrSecurityGuardrail"); if(sg) sg.textContent = fmtNum(sr["unknown-guardrail"] || 0);
      var rcEl = $("#gvGrRefusalChain");
      if(rcEl){
        var rc = d.refusal_chain || null;
        if(!rc || Number(rc.refusals || 0) === 0){
          rcEl.innerHTML = '<p style="color:var(--text-2); margin:0">No upstream content refusals yet.</p>';
        } else {
          var last = (rc.last_provider || rc.last_model)
            ? escHtml((rc.last_provider || "—") + " / " + (rc.last_model || "—")) + (rc.last_at ? " · " + escHtml(new Date(rc.last_at).toLocaleTimeString()) : "")
            : "—";
          rcEl.innerHTML =
            '<div class="score-row"><span class="t">Content refusals seen</span><span class="v">' + fmtNum(rc.refusals || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Served by a refusal-chain hop</span><span class="v">' + fmtNum(rc.served_via_refusal || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Honest refusals (chain exhausted, 403 / -32001)</span><span class="v">' + fmtNum(rc.exhausted || 0) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent refusing target</span><span class="v" style="font-size:12.5px">' + last + '</span></div>';
        }
      }
      var foEl = $("#gvGrFailover243");
      if(foEl){
        var fo = d.failover_243 || null;
        var escapes = fo ? Number(fo.pin_escapes || 0) : 0;
        var replays = fo ? Number(fo.tool_replays_suppressed || 0) : 0;
        var early = Number(d.early_refusals || 0);
        var named = Number(d.stream_errors_named || 0);
        if(escapes === 0 && replays === 0 && early === 0 && named === 0){
          foEl.innerHTML = '<p style="color:var(--text-2); margin:0">No pin escapes yet.</p>';
        } else {
          var lastPin = (fo && fo.last_pin) ? escHtml(fo.last_pin + " → " + (fo.last_escaped_to || "—")) + (fo.last_escape_at ? " · " + escHtml(new Date(fo.last_escape_at).toLocaleTimeString()) : "") : "—";
          foEl.innerHTML =
            '<div class="score-row"><span class="t">Pin escapes (pinned deployment failed, next target served)</span><span class="v">' + fmtNum(escapes) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent escape</span><span class="v" style="font-size:12.5px">' + lastPin + '</span></div>' +
            '<div class="score-row"><span class="t">Delivered tool calls suppressed on fallback (never replayed)</span><span class="v">' + fmtNum(replays) + '</span></div>' +
            '<div class="score-row"><span class="t">Keys refused before the body was read (over budget / over traffic)</span><span class="v">' + fmtNum(early) + '</span></div>' +
            '<div class="score-row"><span class="t">Stream errors that named their deployment</span><span class="v">' + fmtNum(named) + '</span></div>';
        }
      }
      var frEl = $("#gvGrFailover257");
      if(frEl){
        var fr = d.failover_257 || null;
        var cross = fr ? Number(fr.cross_region || 0) : 0;
        var equiv = fr ? Number(fr.equivalent_model || 0) : 0;
        var host = fr ? Number(fr.self_hosted || 0) : 0;
        if(cross === 0 && equiv === 0 && host === 0){
          frEl.innerHTML = '<p style="color:var(--text-2); margin:0">No region-aware failovers yet.</p>';
        } else {
          var lastStep = (fr && fr.last_step) ? escHtml(fr.last_step + (fr.last_provider ? " → " + fr.last_provider : "") + (fr.last_model ? " / " + fr.last_model : "")) + (fr.last_at ? " · " + escHtml(new Date(fr.last_at).toLocaleTimeString()) : "") : "—";
          frEl.innerHTML =
            '<div class="score-row"><span class="t">Same model, another region (cross-region failover)</span><span class="v">' + fmtNum(cross) + '</span></div>' +
            '<div class="score-row"><span class="t">Equivalent model from another provider</span><span class="v">' + fmtNum(equiv) + '</span></div>' +
            '<div class="score-row"><span class="t">Self-hosted open-weight model (last resort)</span><span class="v">' + fmtNum(host) + '</span></div>' +
            '<div class="score-row"><span class="t">Most recent region step</span><span class="v" style="font-size:12.5px">' + lastStep + '</span></div>';
        }
      }
      var ksEl = $("#gvGrKeyScoping");
      if(ksEl){
        var ks = d.key_scoping || null;
        var scoped = ks ? Number(ks.scoped_keys || 0) : 0;
        var total = ks ? Number(ks.total_keys || 0) : 0;
        var evals = ks ? Number(ks.scoped_evals || 0) : 0;
        if(!ks || scoped === 0){
          ksEl.innerHTML = '<p style="color:var(--text-2); margin:0">No key scopes a list — every key runs global config.</p>';
        } else {
          var ksRows = (ks.keys || []).map(function(k){
            var names = (k.guardrails || []).map(function(g){ return escHtml(g); }).join(", ");
            return '<div class="score-row"><span class="t">' + escHtml(k.name || k.id || "") + ' <span class="mono">' + escHtml(k.id || "") + '</span></span><span class="v" style="font-size:12.5px">' + names + '</span></div>';
          }).join("");
          ksEl.innerHTML =
            '<div class="score-row"><span class="t">Keys running only their listed guardrails</span><span class="v">' + fmtNum(scoped) + ' of ' + fmtNum(total) + '</span></div>' +
            '<div class="score-row"><span class="t">Request-stage evaluations under a scope (since start)</span><span class="v">' + fmtNum(evals) + '</span></div>' + ksRows;
        }
      }
      var pill = $("#gvGrPill");
      if(pill){
        var blocks = [];
        if(cfg.block_pii) blocks.push("PII");
        if(cfg.block_secrets) blocks.push("secrets");
        if(cfg.block_injection) blocks.push("injection");
        pill.textContent = blocks.length ? "Blocking: " + blocks.join(", ") : "Log redaction always on";
      }
      var cfgTable = $("#gvGrConfigTable"), cfgBody = $("#gvGrConfigBody"), cfgEmpty = $("#gvGrConfigEmpty");
      if(cfgTable && cfgBody && cfgEmpty){
        var types = d.types || [];
        if(types.length === 0){
          cfgTable.style.display = "none";
          cfgEmpty.textContent = "No guardrail types reported.";
          cfgEmpty.style.display = "";
        } else {
          cfgEmpty.style.display = "none";
          cfgTable.style.display = "";
          cfgBody.innerHTML = types.map(function(t){
            var kind = t.kind || "custom";
            var blocking = (kind === "pii" && cfg.block_pii) || (kind === "secret" && cfg.block_secrets) || (kind === "injection" && cfg.block_injection);
            var action = blocking ? "block (403)" : "redact in logs";
            var custom = (kind === "custom") ? "yes" : "—";
            return '<tr><td class="mono">' + escHtml(t.pattern) + '</td><td>' + action + '</td><td>' + custom + '</td><td>' + (t.enabled ? "on" : "off") + '</td></tr>';
          }).join("");
        }
      }
      var asyncTable = $("#gvGrAsyncTable"), asyncBody = $("#gvGrAsyncBody"), asyncEmpty = $("#gvGrAsyncEmpty");
      if(asyncTable && asyncBody && asyncEmpty){
        var asyncList = d.async || [];
        if(asyncList.length === 0){
          asyncTable.style.display = "none";
          asyncEmpty.textContent = "No async guardrails configured.";
          asyncEmpty.style.display = "";
        } else {
          asyncEmpty.style.display = "none";
          asyncTable.style.display = "";
          asyncBody.innerHTML = asyncList.map(function(a){
            var status = a.has_checker ? "checker registered" : "no checker (config only)";
            return '<tr><td><b style="color:var(--text)">' + escHtml(a.name || "") + '</b></td><td class="mono">' + escHtml(a.kind || "") + '</td><td class="mono">' + escHtml(a.endpoint || "—") + '</td><td>' + escHtml(a.mode || "sync") + '</td><td>' + status + '</td></tr>';
          }).join("");
        }
      }
    }).catch(function(err){
      if(err && err.message === "needs-key") return; /* key card already shown */
      var ec = $("#gvGuardrailsErrorCard"), el = $("#gvGuardrailsError");
      if(ec && el){ el.textContent = "Could not load guardrails: " + (err && err.message ? err.message : "fetch failed"); ec.style.display = "block"; }
    });
  }
  if($("#gvGuardrailsRefreshBtn")){ $("#gvGuardrailsRefreshBtn").addEventListener("click", function(){ gvLoadGuardrails(false); }); }
  if($("#gvGuardrailsLoadBtn")){ $("#gvGuardrailsLoadBtn").addEventListener("click", function(){ gvLoadGuardrails(true); }); }
  if($("#guardrailsRefreshConfigBtn")){ $("#guardrailsRefreshConfigBtn").addEventListener("click", function(){ gvLoadGuardrails(false); }); }

  /* ---------- A9.1.2 Cost Estimation (P3-C) ----------
     POST /api/cost/estimate prices a request locally (no provider
     call): the server counts the prompt tokens, estimates the
     completion leg and prices both from the price book.
     POST /api/cost/reconcile compares a past estimate with the usage
     a provider actually reported. Both are admin-scoped, so the
     operator key is sent via adminHeaders() and never stored. Every
     figure shown is the server's; an unpriced model reads as
     unknown, never $0. */
  function costEstShowResult(d){
    var box = $("#costEstResult"); if(!box) return;
    box.style.display = "block";
    var set = function(id, v){ var el = $("#" + id); if(el) el.textContent = v; };
    set("costEstOutModel", d.model || "—");
    set("costEstOutPromptTokens", d.prompt_tokens != null ? (fmtNum(d.prompt_tokens) + (d.prompt_tokens_source ? " (" + d.prompt_tokens_source + ")" : "")) : "—");
    set("costEstOutEstCompletion", d.estimated_completion_tokens != null ? (fmtNum(d.estimated_completion_tokens) + (d.completion_tokens_source ? " (" + d.completion_tokens_source + ")" : "")) : "—");
    set("costEstOutCost", d.cost_known ? ("$" + Number(d.estimated_cost_usd || 0).toFixed(6)) : "unknown");
    set("costEstOutCostKnown", d.cost_known ? "yes" : "no");
    set("costEstOutPriceSource", d.price_source || "unknown");
    var bd = d.breakdown || {};
    var bdEl = $("#costEstOutBreakdown");
    if(bdEl){
      var rows = [];
      rows.push('<div class="score-row"><span class="t">Input leg</span><span class="v">' + (bd.input_price_per_1m != null ? "$" + Number(bd.input_cost_usd || 0).toFixed(6) : "unpriced") + '</span></div>');
      rows.push('<div class="score-row"><span class="t">Output leg</span><span class="v">' + (bd.output_price_per_1m != null ? "$" + Number(bd.output_cost_usd || 0).toFixed(6) : "unpriced") + '</span></div>');
      if(bd.cached_input_price_per_1m != null) rows.push('<div class="score-row"><span class="t">Cached-input rate (per 1M)</span><span class="v">$' + Number(bd.cached_input_price_per_1m).toFixed(4) + '</span></div>');
      bdEl.innerHTML = rows.join("");
    }
    var warnEl = $("#costEstOutWarning");
    if(warnEl) warnEl.textContent = d.warning || d.estimate_note || "";
  }
  function costEstimateRun(){
    var errEl = $("#costEstError");
    var model = ($("#costEstModel") || {value:""}).value.trim();
    var msgsRaw = ($("#costEstMessages") || {value:""}).value.trim();
    if(!model){ if(errEl) errEl.textContent = "Model is required."; return; }
    var messages;
    try { messages = msgsRaw ? JSON.parse(msgsRaw) : []; }
    catch(e){ if(errEl) errEl.textContent = "Messages must be a JSON array: " + e.message; return; }
    if(!Array.isArray(messages) || messages.length === 0){ if(errEl) errEl.textContent = "Messages must be a non-empty JSON array."; return; }
    if(errEl) errEl.textContent = "";
    var maxTok = parseInt(($("#costEstMaxTokens") || {value:""}).value, 10);
    var body = {model: model, messages: messages};
    if(maxTok > 0) body.max_tokens = maxTok;
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/api/cost/estimate", {method: "POST", headers: headers, body: JSON.stringify(body)}).then(function(r){
      if(r.status === 401 || r.status === 403){ var kc = $("#costEstKeyCard"); if(kc) kc.style.display = "block"; throw new Error("needs-key"); }
      if(!r.ok) return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); });
      return r.json();
    }).then(function(d){
      var kc = $("#costEstKeyCard"); if(kc) kc.style.display = "none";
      var ec = $("#costEstErrorCard"); if(ec) ec.style.display = "none";
      costEstShowResult(d);
    }).catch(function(err){
      if(err && err.message === "needs-key") return;
      var ec = $("#costEstErrorCard"), el = $("#costEstError");
      if(el) el.textContent = "Could not estimate: " + (err && err.message ? err.message : "fetch failed");
      if(ec) ec.style.display = "block";
    });
  }
  if($("#costEstimateBtn")){ $("#costEstimateBtn").addEventListener("click", costEstimateRun); }
  if($("#costEstLoadBtn")){ $("#costEstLoadBtn").addEventListener("click", costEstimateRun); }
  if($("#costEstimateClearBtn")){ $("#costEstimateClearBtn").addEventListener("click", function(){
    ["costEstModel", "costEstMaxTokens", "costEstMessages"].forEach(function(id){ var el = $("#" + id); if(el) el.value = ""; });
    var box = $("#costEstResult"); if(box) box.style.display = "none";
    var ec = $("#costEstErrorCard"); if(ec) ec.style.display = "none";
  }); }
  function costReconcileRun(){
    var errEl = $("#costReconError");
    var get = function(id){ return ($("#" + id) || {value:""}).value.trim(); };
    var model = get("costReconModel");
    if(!model){ if(errEl) errEl.textContent = "Model is required."; return; }
    if(errEl) errEl.textContent = "";
    var body = {
      model: model,
      estimated_cost_usd: parseFloat(get("costReconEstCost") || "0") || 0,
      estimate_known: !!($("#costReconEstKnown") && $("#costReconEstKnown").checked),
      usage: {
        prompt_tokens: parseInt(get("costReconPromptTokens") || "0", 10) || 0,
        completion_tokens: parseInt(get("costReconCompletionTokens") || "0", 10) || 0
      },
      split_known: !!($("#costReconSplitKnown") && $("#costReconSplitKnown").checked)
    };
    var headers = adminHeaders();
    if(!headers) return;
    fetch("/api/cost/reconcile", {method: "POST", headers: headers, body: JSON.stringify(body)}).then(function(r){
      if(r.status === 401 || r.status === 403){ var kc = $("#costEstKeyCard"); if(kc) kc.style.display = "block"; throw new Error("needs-key"); }
      if(!r.ok) return r.json().then(function(j){ throw new Error("HTTP " + r.status + (j && j.error && j.error.message ? ": " + j.error.message : "")); });
      return r.json();
    }).then(function(d){
      var kc = $("#costEstKeyCard"); if(kc) kc.style.display = "none";
      var out = $("#costReconResult"); if(out) out.style.display = "block";
      var set = function(id, v){ var el = $("#" + id); if(el) el.textContent = v; };
      set("costReconOutStatus", d.status || "—");
      set("costReconOutEst", "$" + Number(d.estimated_cost_usd || 0).toFixed(6));
      var actualKnown = (d.status === "reconciled" || d.status === "estimate_unknown");
      set("costReconOutActual", actualKnown ? ("$" + Number(d.actual_cost_usd || 0).toFixed(6)) : "unknown");
      set("costReconOutVariance", d.status === "reconciled"
        ? ("$" + Number(d.variance_usd || 0).toFixed(6) + (d.variance_pct != null ? " (" + Number(d.variance_pct).toFixed(2) + "%)" : ""))
        : "— (shown only when both sides are priced)");
      set("costReconOutNote", d.note || "");
    }).catch(function(err){
      if(err && err.message === "needs-key") return;
      var ec = $("#costEstErrorCard"), el = $("#costEstError");
      if(el) el.textContent = "Could not reconcile: " + (err && err.message ? err.message : "fetch failed");
      if(ec) ec.style.display = "block";
    });
  }
  if($("#costReconBtn")){ $("#costReconBtn").addEventListener("click", costReconcileRun); }

  /* ---------- A9.2 Organization / Team actions: Manage row action ----------
     The Organizations table gains a Manage action per row; it opens the
     Organization / Team actions view with that org pre-selected in the
     create-team and set-role forms, so the operator never retypes the id. */
  document.addEventListener("click", function(e){
    var b = e.target && e.target.closest ? e.target.closest("[data-org-manage]") : null;
    if(!b) return;
    var orgId = b.getAttribute("data-org-manage") || "";
    var sel = $("#orgActionsSelected");
    if(sel) sel.textContent = orgId ? ("Managing organization " + orgId) : "No organization selected — pick one from Organizations, or type ids below.";
    var orgInput = $("#teamCreateOrgId"); if(orgInput) orgInput.value = orgId;
    var roleOrg = $("#roleOrgId"); if(roleOrg) roleOrg.value = orgId;
    go("org-actions");
  });


  /* ---------- Plugins: live registry + counts ---------- */
  /* Everything comes from GET /dashboard/plugins — one row per
     registered plugin with its hook points and real per-hook
     call/error/denial/panic counts, plus the response-log
     plugin's recent response shapes (never content). No plugins
     means the honest empty state, never invented rows. */
  function loadPlugins(){
    fetch("/dashboard/plugins").then(function(r){ return r.json(); }).then(function(d){
      var list = Array.isArray(d.plugins) ? d.plugins : [];
      var count = $("#plCount"); if(count) count.textContent = String(list.length);
      var calls = 0, denials = 0, panics = 0;
      list.forEach(function(p){
        var s = p.stats || {};
        Object.keys(s).forEach(function(h){
          calls += s[h].calls || 0;
          denials += s[h].denials || 0;
          panics += s[h].panics || 0;
        });
      });
      var callsEl = $("#plCalls"); if(callsEl) callsEl.textContent = String(calls);
      var denEl = $("#plDenials"); if(denEl) denEl.textContent = String(denials) + " / " + String(panics);
      var rows = $("#plRows");
      var empty = $("#plRowsEmpty");
      if(rows){
        if(!list.length){
          rows.innerHTML = "";
          if(empty) empty.style.display = "";
        } else {
          if(empty) empty.style.display = "none";
          rows.innerHTML = list.map(function(p){
            var s = p.stats || {};
            var hookNames = {pre_request: "pre-request", post_response: "post-response", provider_adapter: "adapter" + (p.adapter_for ? " (" + escHtml(p.adapter_for) + ")" : "")};
            var hooks = (p.hooks || []).map(function(h){ return hookNames[h] || h; }).join(", ");
            var c = 0, e = 0, dn = 0, pn = 0;
            Object.keys(s).forEach(function(h){ c += s[h].calls || 0; e += s[h].errors || 0; dn += s[h].denials || 0; pn += s[h].panics || 0; });
            /* Allowed = calls the plugin did not deny: for a
               pre-request plugin (cost-cap) that is the real
               allow count; denials are the real deny count. */
            var allowed = c - dn;
            return "<tr><td><b style=\"color:var(--text)\">" + escHtml(p.name) + "</b>" +
              (p.builtin ? " <span class=\"pill flat\">built-in</span>" : "") +
              "<br><span style=\"color:var(--text-2); font-size:12.5px\">" + escHtml(p.description || "") + "</span></td>" +
              "<td>" + escHtml(hooks) + "</td><td>" + c + "</td><td>" + allowed + "</td><td>" + e + "</td><td>" + dn + "</td><td>" + pn + "</td></tr>";
          }).join("");
        }
      }
      var recent = [];
      list.forEach(function(p){
        (p.recent || []).forEach(function(ev){ recent.push(ev); });
      });
      /* Cost-cap unpriced models (CHECKLIST 319-320): the served
         models a capped request would refuse 402 for, with the
         pair-price signal. States: not enabled, no cap, all
         priced, or the list — the feed note is the state line. */
      var cc = d.cost_cap || {};
      var ccHead = $("#ccHead");
      if(ccHead){
        if(!cc.enabled){ ccHead.textContent = "Not enabled"; }
        else if(!(cc.cap_usd_per_request > 0)){ ccHead.textContent = "No cap configured"; }
        else { ccHead.textContent = "Cap $" + Number(cc.cap_usd_per_request).toFixed(6) + " per request · " + (cc.models_checked || 0) + " models checked"; }
      }
      var ccRows = $("#ccRows");
      var ccEmpty = $("#ccRowsEmpty");
      var ccEmptyText = $("#ccEmptyText");
      var unpriced = Array.isArray(cc.unpriced_models) ? cc.unpriced_models : [];
      if(ccRows){
        if(!unpriced.length){
          ccRows.innerHTML = "";
          if(ccEmpty) ccEmpty.style.display = "";
          if(ccEmptyText) ccEmptyText.textContent = cc.note || "No models lack a model-level price.";
        } else {
          if(ccEmpty) ccEmpty.style.display = "none";
          ccRows.innerHTML = unpriced.map(function(u){
            return "<tr><td class=\"mono\">" + escHtml(u.model || "—") + "</td><td>" + (u.has_pair_price ? "Yes — add a model-level price" : "No") + "</td></tr>";
          }).join("");
        }
      }
      recent.sort(function(a, b){ return new Date(a.time) - new Date(b.time); });
      var recentEl = $("#plRecent");
      var recentEmpty = $("#plRecentEmpty");
      if(recentEl){
        if(!recent.length){
          recentEl.innerHTML = "";
          if(recentEmpty) recentEmpty.style.display = "";
        } else {
          if(recentEmpty) recentEmpty.style.display = "none";
          recentEl.innerHTML = recent.slice(-20).reverse().map(function(ev){
            var t = ev.time ? new Date(ev.time).toLocaleTimeString() : "—";
            return "<tr><td>" + escHtml(t) + "</td><td class=\"mono\">" + escHtml(ev.model || "—") + "</td><td>" + escHtml(ev.finish_reason || "—") + "</td><td>" + (ev.content_chars || 0) + "</td><td>" + (ev.prompt_tokens || 0) + "</td><td>" + (ev.completion_tokens || 0) + "</td></tr>";
          }).join("");
        }
      }
    }).catch(function(){ /* leave the honest empty state */ });
  }
  var plBtn = $("#pluginsRefreshBtn");
  if(plBtn){ plBtn.addEventListener("click", loadPlugins); }
  setInterval(function(){
    var v = $("#view-plugins");
    if(v && v.classList.contains("on")) loadPlugins();
  }, 5000);

  /* ---------- Verification status (CHECKLIST 241-242): what is
     proven in-VM vs what still needs CI / a live browser / a second
     host / real Docker — live from GET /dashboard/verification.
     Proven items get the green verified badge; unproven items get
     the grey unverified badge and NEVER a green tick, however
     confident the config looks. The feed and
     docs/live-verification-backlog.md carry the same item ids. */
  function loadVerification(){
    fetch("/dashboard/verification").then(function(r){ return r.json(); }).then(function(d){
      var list = Array.isArray(d.items) ? d.items : [];
      var provenEl = $("#verifProven"); if(provenEl) provenEl.textContent = String(d.proven != null ? d.proven : 0);
      var unprovenEl = $("#verifUnproven"); if(unprovenEl) unprovenEl.textContent = String(d.unproven != null ? d.unproven : 0);
      var firstTagEl = $("#verifFirstTag");
      if(firstTagEl){
        var n = 0;
        list.forEach(function(it){ if(it.status === "needs-ci" || it.status === "needs-first-tag") n++; });
        firstTagEl.textContent = String(n);
      }
      var rows = $("#verifRows");
      var empty = $("#verifEmpty");
      if(rows){
        if(!list.length){
          rows.innerHTML = "";
          if(empty) empty.style.display = "";
        } else {
          if(empty) empty.style.display = "none";
          rows.innerHTML = list.map(function(it){
            var badge, needsLabel;
            if(it.status === "proven-in-vm"){
              badge = '<span class="verif-badge verified"><span class="dot"></span>Proven in VM</span>';
              needsLabel = "—";
            } else {
              var needsText = { "needs-ci": "CI on first tag", "needs-first-tag": "First real tag", "needs-live-browser": "Live browser", "needs-second-host": "Second host", "needs-docker": "Real Docker host" }[it.status] || (it.needs || "Unproven");
              badge = '<span class="verif-badge unverified"><span class="dot"></span>Not proven</span>';
              needsLabel = escHtml(it.needs || needsText);
            }
            return "<tr><td><b style=\"color:var(--text)\">" + escHtml(it.id || "") + "</b> — " + escHtml(it.title || "") +
              "<br><span style=\"color:var(--text-2); font-size:12.5px\">" + escHtml(it.doc || "") + "</span></td>" +
              "<td>" + badge + "</td><td>" + needsLabel + "</td><td style=\"color:var(--text-2); font-size:12.5px\">" + escHtml(it.evidence || "") + "</td></tr>";
          }).join("");
        }
      }
      var note = $("#verifNote");
      if(note) note.textContent = d.note || "";
    }).catch(function(){ /* leave the honest empty state */ });
  }
  var verifBtn = $("#verifRefreshBtn");
  if(verifBtn){ verifBtn.addEventListener("click", loadVerification); }

  /* ---------- MCP & CLI: live tool list + counts ---------- */
  /* Everything comes from GET /dashboard/mcp — the same tool list
     the stdio server offers, plus live provider/model counts from
     the registry. No keys, no base URLs. Before the feed answers,
     the tables stay empty and the status card keeps its honest
     "no status yet" text.
     CHECKLIST 142 (MCP selector mode): the same feed also carries
     the selector state — mode (selector/direct/off), loop cap,
     configured MCP servers, the two selector meta-tools vs the
     full direct tool list, and the live tool-call counters. All
     of it is rendered below from real feed data; with no servers
     configured the section says so instead of inventing tools.
     M9.7: the tools table also shows each tool's required scopes
     (from the M9.1 scope table, via the same feed); remote
     transport toggles come from GET/POST /api/mcp/status and the
     audit table from GET /api/mcp/audit (paginated, newest first;
     inputs are SHA-256 hashes, outputs truncated — never raw
     arguments). The toggle POST needs an admin key; without one
     it fails honestly with a toast and the live value is
     re-rendered.
     M10-13: the three GET feeds are AuthExempt by design
     (guard.go:116-118; mcp.go header — the payloads carry no
     secrets), so these loaders stay bare keyless fetches and must
     NOT be "fixed" into adminHeaders() calls: there is no
     needs-key card for the reads and the 5s refresh needs no
     keyed-load guard (it only re-reads keyless GETs). Only the
     toggle POST below uses adminHeaders(). The Tools capsule
     shows the live tool/scope counts from this same feed —
     never the sector-typical 110/33. A feed that does not answer
     renders "Could not load", never a stale "Checking…". */
  /* ---------- Headless mode & first-run wizard (CHECKLIST 197-198):
     live from GET /dashboard/headless. A dashboard server always
     reports headless: off — a headless server has no dashboard to
     ask. The wizard re-run is a terminal command: the button copies
     it, it never pretends to run it from the browser. ---------- */
  function loadHeadless(){
    fetch("/dashboard/headless").then(function(r){ return r.json(); }).then(function(d){
      if(!d) return;
      var pill = $("#headlessPill");
      var detail = $("#headlessDetail");
      if(pill) pill.textContent = d.headless ? "Headless — API only" : "Dashboard server";
      if(detail){
        detail.innerHTML =
          '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Headless mode: <b style="color:var(--text)">' + (d.headless ? "ON — API only, no dashboard" : "OFF — dashboard on") + '</b>.</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">' + escHtml(d.note || "") + '</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">Headless server: <span class="mono" style="color:var(--text)">' + escHtml(d.headless_command || "codvian-router serve --headless") + '</span> — needs a gateway key.</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">Re-run the first-run wizard: <span class="mono" style="color:var(--text)" id="headlessWizardCmd">' + escHtml(d.wizard_command || "codvian-router init --wizard") + '</span> — adds a provider, never overwrites.</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">Launch a CLI through the router: <span class="mono" style="color:var(--text)">' + escHtml(d.run_command || "codvian-router run <cli> --model <model>") + '</span> — starts its own gateway if none runs.</p>';
      }
    }).catch(function(){ /* leave the honest checking state */ });
  }
  var headlessBtn = $("#headlessRefreshBtn");
  if(headlessBtn){ headlessBtn.addEventListener("click", loadHeadless); }
  var headlessCopyBtn = $("#headlessCopyWizardBtn");
  if(headlessCopyBtn){ headlessCopyBtn.addEventListener("click", function(){
    var cmd = $("#headlessWizardCmd");
    var text = cmd ? cmd.textContent : "codvian-router init --wizard";
    if(navigator.clipboard && navigator.clipboard.writeText){ navigator.clipboard.writeText(text); }
    headlessCopyBtn.textContent = "Copied — paste it in a terminal";
    setTimeout(function(){ headlessCopyBtn.textContent = "Copy wizard command"; }, 3000);
  }); }
  /* ---------- Settings status lines (M10-14) ----------
     The 5 former switches had no backend (B8 not landed), so they
     are read-only lines now. Each line is sourced from a live feed
     and says so; nothing here claims an on/off state no feed
     reports. The listen address likewise comes from
     GET /dashboard/guard (status.listen); when the feed says
     "unknown" the documented default 127.0.0.1:20128 is shown
     labelled as the default, never as a measured value. */
  function loadSettingsStatus(){
    function setText(id, text){ var el = $(id); if(el) el.textContent = text; }
    /* Automatic failover + prompt cache: failovers since start and
       cached-token totals from the usage feed (30d default). */
    fetch("/dashboard/usage").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var fo = Number((d && d.failovers_since_start) || 0);
      var sum = (d && d.summary) || {};
      setText("#stFailover", fo === 0
        ? "No failovers since start — nothing has needed a retry yet (GET /dashboard/usage)."
        : fo + " failover" + (fo === 1 ? "" : "s") + " since start (GET /dashboard/usage).");
      var cached = Number(sum.cached_tokens || 0);
      var withCached = Number(sum.requests_with_cached_tokens || 0);
      setText("#stCachePin", cached === 0
        ? "No cached prompt tokens in the last 30 days (GET /dashboard/usage) — pinning itself is not reported by any live feed."
        : fmtNum(cached) + " cached prompt tokens across " + fmtNum(withCached) + " request" + (withCached === 1 ? "" : "s") + " in the last 30 days (GET /dashboard/usage) — pinning itself is not reported by any live feed.");
    }).catch(function(){
      setText("#stFailover", "Failover counts unavailable — the feed could not be reached.");
      setText("#stCachePin", "Prompt-cache counts unavailable — the feed could not be reached.");
    });
    /* Last request attempts (trace feed): more than one attempt
       means a failover actually ran on the most recent request. */
    fetch("/dashboard/trace").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var atts = Array.isArray(d && d.attempts) ? d.attempts : [];
      var cur = $("#stFailover");
      if(!cur) return;
      if(atts.length === 0){ cur.textContent += " No requests yet, so no last-request trace (GET /dashboard/trace)."; }
      else if(atts.length > 1){ cur.textContent += " Last request took " + atts.length + " attempts (GET /dashboard/trace)."; }
      else { cur.textContent += " Last request took 1 attempt (GET /dashboard/trace)."; }
    }).catch(function(){ /* the usage line already carries the honest state */ });
    /* Cost-aware routing: the live global strategy decides how
       "auto" scores providers; cheapest / cheap score by cost. */
    fetch("/dashboard/strategies").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var g = (d && d.global_strategy) || "balanced";
      var costFirst = (g === "cheapest" || g === "cheap");
      setText("#stCostAware", "Global strategy is \u201c" + g + "\u201d (GET /dashboard/strategies)" + (costFirst ? " — cost-first scoring for \u201cauto\u201d." : " — change it in the Routing strategy picker above to score by cost."));
    }).catch(function(){ setText("#stCostAware", "Strategy unavailable — the feed could not be reached."); });
    /* Health checks: per-provider last outcome from the providers
       feed (ok / down / unknown = never checked). */
    fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var list = Array.isArray(d && d.providers) ? d.providers : [];
      if(list.length === 0){ setText("#stHealth", "No providers configured — nothing to check (GET /api/providers)."); return; }
      var ok = 0, down = 0, unk = 0;
      list.forEach(function(p){ if(p.health_status === "ok") ok++; else if(p.health_status === "down") down++; else unk++; });
      setText("#stHealth", ok + " ok · " + down + " down · " + unk + " never checked, of " + list.length + " provider" + (list.length === 1 ? "" : "s") + " (GET /api/providers).");
    }).catch(function(){ setText("#stHealth", "Provider health unavailable — the feed could not be reached."); });
    /* Request logging: the log feed answering proves the store is
       live; the most recent entry's time, or the honest empty. */
    fetch("/dashboard/logs?limit=1&filter=all").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var evs = Array.isArray(d && d.events) ? d.events : [];
      if(evs.length === 0){ setText("#stLogging", "Request log is answering and empty — no requests recorded yet (GET /dashboard/logs)."); return; }
      var when = evs[0].ts ? new Date(evs[0].ts).toLocaleString() : "";
      setText("#stLogging", "Request log is answering — most recent entry" + (when ? " " + when : "") + " (GET /dashboard/logs).");
    }).catch(function(){ setText("#stLogging", "Request log unavailable — the feed could not be reached."); });
    /* Listen address: live from the guard feed; the documented
       default only when the feed cannot name it. */
    fetch("/dashboard/guard").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var listen = d && d.status && d.status.listen;
      if(listen && listen !== "unknown"){ setText("#listenAddrLine", listen + " (live, GET /dashboard/guard)."); return; }
      setText("#listenAddrLine", "127.0.0.1:20128 (default — the live address was not reported by GET /dashboard/guard).");
    }).catch(function(){ setText("#listenAddrLine", "127.0.0.1:20128 (default — GET /dashboard/guard could not be reached)."); });
  }
  /* Refresh while Settings is open, like the other sections. */
  setInterval(function(){
    var v = $("#view-settings");
    if(v && v.classList.contains("on")){ loadHeadless(); loadSettingsStatus(); loadModalityBridge(); }
  }, 5000);

  function loadMCP(){
    fetch("/dashboard/mcp").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      if(!d) return;
      var pill = $("#mcpPill");
      if(pill) pill.textContent = d.ready ? "Ready" : "No registry yet";
      var detail = $("#mcpDetail");
      if(detail){
        detail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">MCP transport <span class="mono" style="color:var(--text)">' + escHtml(d.transport || "stdio") + '</span> — start with <span class="mono" style="color:var(--text)">' + escHtml(d.command || "codvian-router mcp") + '</span>. Listening on <span class="mono" style="color:var(--text)">' + escHtml(d.listen || "unknown") + '</span>.</p>' +
          '<p style="margin:8px 0 0; font-size:13.5px; color:var(--text-2)">' + (d.ready
            ? '<b style="color:var(--text)">' + fmtNum(d.providers) + ' provider' + (d.providers === 1 ? "" : "s") + '</b> · <b style="color:var(--text)">' + fmtNum(d.models) + ' model' + (d.models === 1 ? "" : "s") + '</b> visible to MCP clients right now.'
            : 'No registry is wired yet — the tools still answer, with zero providers and models, until a provider is added.') + '</p>';
      }
      /* Selector mode: mode pill, per-server table, selector-vs-
         direct exposure, and the live tool-call counters. */
      var modePill = $("#mcpModePill");
      var mode = d.mode || "off";
      if(modePill) modePill.textContent = mode === "off" ? "Off — no MCP servers" : (mode === "direct" ? "Direct" : "Selector");
      var selDetail = $("#mcpSelectorDetail");
      if(selDetail){
        if(mode === "off"){
          selDetail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Selector off — no MCP servers configured.</p>';
        } else {
          var sel = Array.isArray(d.selector_tools) ? d.selector_tools : [];
          selDetail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Mode <b style="color:var(--text)">' + escHtml(mode) + '</b> — loop cap <b style="color:var(--text)">' + fmtNum(d.max_iterations || 0) + '</b> follow-up model calls per request (the loop stops honestly at the cap instead of looping forever). ' +
            (mode === "selector"
              ? 'Selector injects exactly <b style="color:var(--text)">2</b> meta-tools into each non-streaming request — <span class="mono" style="color:var(--text)">' + sel.map(escHtml).join('</span>, <span class="mono" style="color:var(--text)">') + '</span> — no matter how many servers or tools are configured, so prompts stay small.'
              : 'Direct injects all <b style="color:var(--text)">' + fmtNum(d.direct_tool_count || 0) + '</b> discovered tool schemas into each non-streaming request.') +
            ' Follow-up tool iterations run as in-process model calls, never as a second HTTP request through the gateway. Streaming requests are passed through unchanged (the loop is non-streaming only).</p>';
        }
      }
      var servers = Array.isArray(d.servers) ? d.servers : [];
      var srvBody = $("#mcpServers"); if(srvBody) srvBody.innerHTML = "";
      servers.forEach(function(s){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(s.name || "") + '</td>' +
          '<td style="color:var(--text-2)">' + (s.ok ? "Up" : "Down" + (s.last_error ? " — " + escHtml(s.last_error) : "")) + '</td>' +
          '<td style="color:var(--text-2)">' + fmtNum(s.tools || 0) + ' tool' + ((s.tools || 0) === 1 ? "" : "s") + '</td>';
        if(srvBody) srvBody.appendChild(tr);
      });
      var srvEmpty = $("#mcpServersEmpty");
      if(srvEmpty) srvEmpty.style.display = servers.length ? "none" : "block";
      var counts = $("#mcpSelectorCounts");
      if(counts){
        var tc = d.tool_calls || {};
        var byTool = tc.execute_by_tool || {};
        var perTool = Object.keys(byTool).sort().map(function(k){
          return '<span class="mono" style="color:var(--text)">' + escHtml(k) + '</span> × ' + fmtNum(byTool[k]);
        }).join(" · ");
        counts.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Live tool calls — <b style="color:var(--text)">' + fmtNum(tc.get_calls || 0) + '</b> list calls (<span class="mono" style="color:var(--text)">mcp_tools_get</span>) · <b style="color:var(--text)">' + fmtNum(tc.execute_calls || 0) + '</b> executions (<span class="mono" style="color:var(--text)">mcp_tools_execute</span> / direct tools) · <b style="color:var(--text)">' + fmtNum(tc.loop_runs || 0) + '</b> agent loops, <b style="color:var(--text)">' + fmtNum(tc.loop_iterations || 0) + '</b> follow-up model calls, <b style="color:var(--text)">' + fmtNum(tc.loop_capped || 0) + '</b> stopped at the cap.' +
          (perTool ? '<br>Per tool: ' + perTool + '.' : (tc.execute_calls ? '' : '<br>No tool has been executed yet — counters stay at zero until the first real call.')) + '</p>';
      }
      var tools = Array.isArray(d.tools) ? d.tools : [];
      var body = $("#mcpTools"); if(body) body.innerHTML = "";
      tools.forEach(function(t){
        var tr = document.createElement("tr");
        var scopes = Array.isArray(t.scopes) ? t.scopes : [];
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(t.name || "") + '</td>' +
          '<td style="color:var(--text-2)">' + escHtml(t.description || "") + '</td>' +
          '<td class="mono" style="font-size:12px; color:var(--text-2)">' + (scopes.length ? scopes.map(escHtml).join("<br>") : "—") + '</td>';
        if(body) body.appendChild(tr);
      });
      var empty = $("#mcpToolsEmpty");
      if(empty) empty.style.display = tools.length ? "none" : "block";
      /* M10-13 Tools capsule: the real numbers from this same
         feed — tool count + distinct scopes across the listed
         tools — never the sector-typical 110/33, never hardcoded. */
      var toolsPill = $("#mcpToolsPill");
      if(toolsPill){
        var seenScopes = {};
        tools.forEach(function(t){ (Array.isArray(t.scopes) ? t.scopes : []).forEach(function(s){ seenScopes[s] = true; }); });
        toolsPill.textContent = fmtNum(tools.length) + " tools · " + fmtNum(Object.keys(seenScopes).length) + " scopes";
      }
      loadMCPStatus();
      loadMCPAudit();
    }).catch(function(){
      /* Feed unanswered: honest error, never a stale
         "Checking…" and never rows from an earlier load
         presented as live. The transport/audit sub-feeds were
         not re-read on this refresh either, so their pills say
         the same instead of standing at "Checking…". */
      var failPill = $("#mcpPill");
      if(failPill) failPill.textContent = "Could not load";
      var failDetail = $("#mcpDetail");
      if(failDetail) failDetail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load MCP status — the <span class="mono" style="color:var(--text)">/dashboard/mcp</span> feed did not answer. The tool list below is not live data.</p>';
      var failToolsPill = $("#mcpToolsPill");
      if(failToolsPill) failToolsPill.textContent = "Could not load";
      var failToolsBody = $("#mcpTools");
      if(failToolsBody) failToolsBody.innerHTML = "";
      var failToolsEmpty = $("#mcpToolsEmpty");
      if(failToolsEmpty) failToolsEmpty.style.display = "block";
      /* M10-13 nit-fix: the selector card is fed by this same
         feed, so its mode pill, detail, server rows and live
         counters are stale too — clear them, never leave last-
         good servers/counters standing under the error. */
      var failModePill = $("#mcpModePill");
      if(failModePill) failModePill.textContent = "Could not load";
      var failSelDetail = $("#mcpSelectorDetail");
      if(failSelDetail) failSelDetail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load selector status — the <span class="mono" style="color:var(--text)">/dashboard/mcp</span> feed did not answer.</p>';
      var failServersBody = $("#mcpServers");
      if(failServersBody) failServersBody.innerHTML = "";
      /* Residual nit-fix: #mcpServersEmpty is visible by default
         ("No MCP servers configured") — on a dead feed that claim
         is unproven, so hide it instead of asserting no servers
         exist while the feed is down. */
      var failServersEmpty = $("#mcpServersEmpty");
      if(failServersEmpty) failServersEmpty.style.display = "none";
      var failSelCounts = $("#mcpSelectorCounts");
      if(failSelCounts) failSelCounts.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Live tool-call counts are not live — the feed did not answer.</p>';
      var failTransportsPill = $("#mcpTransportsPill");
      if(failTransportsPill) failTransportsPill.textContent = "Could not load";
      var failAuditPill = $("#mcpAuditPill");
      if(failAuditPill) failAuditPill.textContent = "Could not load";
    });
  }
  /* M9.7: remote transport toggles (GET/POST /api/mcp/status) and
     audit view (GET /api/mcp/audit). Both read live feeds; neither
     invents a state while the feed is unanswered. */
  var mcpSSEEnabled = false, mcpStreamEnabled = false;
  function loadMCPStatus(){
    fetch("/api/mcp/status").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      if(!d) return;
      var sse = d.sse || {}, st = d.streamable || {};
      mcpSSEEnabled = !!sse.enabled;
      mcpStreamEnabled = !!st.enabled;
      var pill = $("#mcpTransportsPill");
      if(pill) pill.textContent = (mcpSSEEnabled ? "SSE on" : "SSE off") + " · " + (mcpStreamEnabled ? "Streamable on" : "Streamable off");
      var sseStatus = $("#mcpSSEStatus");
      if(sseStatus) sseStatus.textContent = mcpSSEEnabled ? "Enabled" : "Disabled";
      var sseSessions = $("#mcpSSESessions");
      if(sseSessions) sseSessions.textContent = fmtNum(sse.sessions || 0) + " session" + ((sse.sessions || 0) === 1 ? "" : "s");
      var sseToggle = $("#mcpSSEToggle");
      if(sseToggle) sseToggle.textContent = mcpSSEEnabled ? "Disable" : "Enable";
      var stStatus = $("#mcpStreamStatus");
      if(stStatus) stStatus.textContent = mcpStreamEnabled ? "Enabled" : "Disabled";
      var stSessions = $("#mcpStreamSessions");
      if(stSessions) stSessions.textContent = fmtNum(st.sessions || 0) + " session" + ((st.sessions || 0) === 1 ? "" : "s");
      var stToggle = $("#mcpStreamToggle");
      if(stToggle) stToggle.textContent = mcpStreamEnabled ? "Disable" : "Enable";
      var note = $("#mcpTransportsNote");
      if(note){
        note.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">' +
          (mcpSSEEnabled || mcpStreamEnabled
            ? 'A disabled transport answers 503 — flip it off to stop remote MCP access on that transport.'
            : 'Both remote transports are off — MCP serves over stdio only until one is enabled.') + '</p>';
      }
    }).catch(function(){
      /* M10-13: a dead status feed says so instead of standing
         at "Checking…" with a possibly stale toggle label.
         Nit-fix: the per-transport status text, session counts
         and Enable/Disable labels are fed by this same feed, so
         reset them too — and the enabled flags, so a toggle
         click after a failed load cannot act on a stale state. */
      var failPill = $("#mcpTransportsPill");
      if(failPill) failPill.textContent = "Could not load";
      mcpSSEEnabled = false;
      mcpStreamEnabled = false;
      var failSSEStatus = $("#mcpSSEStatus");
      if(failSSEStatus) failSSEStatus.textContent = "Could not load";
      var failSSESessions = $("#mcpSSESessions");
      if(failSSESessions) failSSESessions.textContent = "—";
      var failSSEToggle = $("#mcpSSEToggle");
      if(failSSEToggle) failSSEToggle.textContent = "Enable";
      var failStreamStatus = $("#mcpStreamStatus");
      if(failStreamStatus) failStreamStatus.textContent = "Could not load";
      var failStreamSessions = $("#mcpStreamSessions");
      if(failStreamSessions) failStreamSessions.textContent = "—";
      var failStreamToggle = $("#mcpStreamToggle");
      if(failStreamToggle) failStreamToggle.textContent = "Enable";
      var failTransportsNote = $("#mcpTransportsNote");
      if(failTransportsNote) failTransportsNote.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load transport status — the <span class="mono" style="color:var(--text)">/api/mcp/status</span> feed did not answer.</p>';
    });
  }
  function setMCPTransport(transport, enabled){
    var mcpHeaders = adminHeaders();
    if(!mcpHeaders){ loadMCPStatus(); /* restore the toggle text; nothing was sent */ return; }
    fetch("/api/mcp/status", {
      method: "POST",
      headers: mcpHeaders,
      body: JSON.stringify({transport: transport, enabled: enabled})
    }).then(function(r){
      if(!r.ok) throw new Error("save failed (" + r.status + ")");
      return r.json();
    }).then(function(){
      loadMCPStatus();
      toast(enabled ? "Transport enabled" : "Transport disabled");
    }).catch(function(){
      toast("Could not change the transport — it needs an admin key");
      loadMCPStatus();
    });
  }
  var mcpSSEBtn = $("#mcpSSEToggle");
  if(mcpSSEBtn){ mcpSSEBtn.addEventListener("click", function(){ setMCPTransport("sse", !mcpSSEEnabled); }); }
  var mcpStreamBtn = $("#mcpStreamToggle");
  if(mcpStreamBtn){ mcpStreamBtn.addEventListener("click", function(){ setMCPTransport("streamable", !mcpStreamEnabled); }); }
  var mcpAuditOffset = 0;
  function loadMCPAudit(){
    fetch("/api/mcp/audit?limit=50&offset=" + mcpAuditOffset).then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      if(!d) return;
      var pill = $("#mcpAuditPill");
      if(pill) pill.textContent = d.available ? fmtNum(d.total || 0) + " entries" : "No audit log wired";
      var cap = $("#mcpAuditCap");
      if(cap){
        cap.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Cap <b style="color:var(--text)">' + fmtNum(d.cap || 0) + '</b> entries — oldest entries rotate out first; <b style="color:var(--text)">' + fmtNum(d.dropped || 0) + '</b> rotated away so far' +
          (d.available ? '.' : ' — no audit log is wired, so this view stays empty.') + '</p>';
      }
      var entries = Array.isArray(d.entries) ? d.entries : [];
      var body = $("#mcpAuditBody"); if(body) body.innerHTML = "";
      entries.forEach(function(e){
        var tr = document.createElement("tr");
        var hash = e.input_hash || "";
        tr.innerHTML =
          '<td style="color:var(--text-2); white-space:nowrap">' + escHtml(String(e.timestamp || "").slice(0, 19).replace("T", " ")) + '</td>' +
          '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(e.tool || "") + '</td>' +
          '<td style="color:var(--text-2)">' + escHtml((e.caller_kind || "") + " / " + (e.caller_id || "")) + '</td>' +
          '<td style="color:var(--text-2)">' + escHtml(e.decision || "") + (e.reason ? " — " + escHtml(e.reason) : "") + '</td>' +
          '<td class="mono" style="font-size:12px; color:var(--text-2)" title="' + escHtml(hash) + '">' + escHtml(hash.slice(0, 12) || "—") + (hash.length > 12 ? "…" : "") + '</td>' +
          '<td style="color:var(--text-2); max-width:280px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap" title="' + escHtml(e.output_summary || "") + '">' + escHtml(e.output_summary || "—") + '</td>' +
          '<td style="color:var(--text-2)">' + (e.error_code ? fmtNum(e.error_code) : "—") + '</td>';
        if(body) body.appendChild(tr);
      });
      var empty = $("#mcpAuditEmpty");
      if(empty) empty.style.display = entries.length ? "none" : "block";
      var page = $("#mcpAuditPage");
      if(page){
        var total = d.total || 0;
        page.textContent = total
          ? ("Showing " + fmtNum(mcpAuditOffset + 1) + "–" + fmtNum(Math.min(mcpAuditOffset + entries.length, total)) + " of " + fmtNum(total))
          : "No entries";
      }
      var prev = $("#mcpAuditPrev");
      if(prev) prev.disabled = mcpAuditOffset <= 0;
      var next = $("#mcpAuditNext");
      if(next) next.disabled = mcpAuditOffset + entries.length >= (d.total || 0);
    }).catch(function(){
      /* M10-13: a dead audit feed says so instead of standing at
         "Checking…" with an empty table that could read as "no
         calls audited". Nit-fix: clear the audit rows too, so
         last-good entries cannot linger under the error, and
         reset the cap/page text that describes those rows. */
      var failPill = $("#mcpAuditPill");
      if(failPill) failPill.textContent = "Could not load";
      var failAuditBody = $("#mcpAuditBody");
      if(failAuditBody) failAuditBody.innerHTML = "";
      /* Residual nit-fix: #mcpAuditEmpty is visible by default
         ("No tool calls audited yet") — on a dead feed that claim
         is unproven, so hide it instead of letting it stand next
         to the honest "Could not load the audit log" cap. */
      var failAuditEmpty = $("#mcpAuditEmpty");
      if(failAuditEmpty) failAuditEmpty.style.display = "none";
      var failAuditCap = $("#mcpAuditCap");
      if(failAuditCap) failAuditCap.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load the audit log — the <span class="mono" style="color:var(--text)">/api/mcp/audit</span> feed did not answer.</p>';
      var failAuditPage = $("#mcpAuditPage");
      if(failAuditPage) failAuditPage.textContent = "";
    });
  }
  var mcpAuditPrev = $("#mcpAuditPrev");
  if(mcpAuditPrev){ mcpAuditPrev.addEventListener("click", function(){ if(mcpAuditOffset > 0){ mcpAuditOffset = Math.max(0, mcpAuditOffset - 50); loadMCPAudit(); } }); }
  var mcpAuditNext = $("#mcpAuditNext");
  if(mcpAuditNext){ mcpAuditNext.addEventListener("click", function(){ mcpAuditOffset += 50; loadMCPAudit(); }); }
  var mcpBtn = $("#mcpRefreshBtn");
  if(mcpBtn){ mcpBtn.addEventListener("click", loadMCP); }
  /* Refresh while the section is open, so a newly added provider
     shows up in the counts without reopening the page. */
  setInterval(function(){
    var v = $("#view-mcp");
    if(v && v.classList.contains("on")) loadMCP();
  }, 5000);

  /* ---------- A2A: live status, task counts, skills ---------- */
  /* M10-13: reads GET /api/a2a/status through the shared
     adminHeaders() helper — the feed is Tier MANAGEMENT, admin
     scope (guard.go), so an unauthenticated fetch answers 401 in
     the default mode and the section never sends one silently.
     The first load tries without a key (an auth-relaxed server
     answers it); a 401/403 shows the honest needs-key card and a
     "Load with admin key" button re-reads with the key typed fresh
     in the sidebar — the key is read once per load and never
     stored, so the 5s auto-refresh runs only while the last good
     load needed no key, and a keyed load refreshes only on an
     explicit Refresh. Never invents task counts: enabled renders
     the feed's five live counts; disabled renders the feed's
     all-zero counts + fixed skill list (the §3.2 contract values)
     under a Disabled pill that says they are not live activity;
     a 503 shows the honest "store unavailable" message; a failed
     fetch shows an honest error. Skill names are derived from the
     skills array in the response — never hardcoded here. The task
     controls below call the real POST /a2a JSON-RPC endpoint
     (message/send, tasks/get, tasks/cancel) with the operator's
     gateway key; there is still no per-owner task list endpoint, so
     the operator-wide counts above remain the only task listing. */
  var a2aStates = ["submitted", "working", "completed", "failed", "cancelled"];
  var a2aKeyed = false; /* the last successful load sent an admin key */
  var a2aNeedsKey = false; /* the last load was refused for auth */
  function a2aSkillName(id){
    return String(id).split("-").map(function(w){ return w ? w.charAt(0).toUpperCase() + w.slice(1) : w; }).join(" ");
  }
  function loadA2A(useKey){
    var headers = null;
    if(useKey){
      headers = adminHeaders();
      if(!headers) return; /* adminHeaders already toasted */
    }
    var opts = headers ? {headers: headers} : undefined;
    fetch("/api/a2a/status", opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("HTTP " + r.status); e.auth = true; throw e; }
      if(r.status === 503){ var e2 = new Error("store unavailable"); e2.storeUnavailable = true; throw e2; }
      if(!r.ok) throw new Error("status " + r.status);
      return r.json();
    }).then(function(d){
      if(!d) return;
      a2aKeyed = !!useKey;
      a2aNeedsKey = false;
      var keyCard = $("#a2aNeedsKey");
      if(keyCard) keyCard.style.display = "none";
      var enabled = !!d.enabled;
      var pill = $("#a2aPill");
      if(pill){
        pill.className = "status-chip " + (enabled ? "ok" : "off");
        pill.innerHTML = '<span class="dot ' + (enabled ? "green" : "grey") + '"></span>' + (enabled ? "Enabled" : "Disabled");
      }
      var detail = $("#a2aDetail");
      if(detail){
        detail.innerHTML = enabled
          ? '<p style="margin:0; font-size:13.5px; color:var(--text-2)">A2A is enabled — remote agents can submit tasks over JSON-RPC at <span class="mono" style="color:var(--text)">/a2a</span>. Protocol <span class="mono" style="color:var(--text)">' + escHtml(d.protocol_version || "unknown") + '</span>.</p>'
          : '<p style="margin:0; font-size:13.5px; color:var(--text-2)">A2A is disabled — no tasks are accepted and no task counts are live. The tables below show the feed\u2019s all-zero counts and the fixed skill list while disabled — not live activity. Enable it with <span class="mono" style="color:var(--text)">a2a_enabled</span> in config, then restart.</p>';
      }
      var proto = $("#a2aProtoVer");
      if(proto) proto.textContent = d.protocol_version || "unknown";
      /* Task counts: the five states from the live feed, in both
         states. When enabled these are live counts; when disabled
         the feed answers all-zero counts by contract (§3.2) and
         the Disabled pill + detail above say they are not live
         activity — the zeros are the feed's values, never invented
         here. */
      var counts = d.tasks_by_state || {};
      var tasksBody = $("#a2aTasks");
      if(tasksBody) tasksBody.innerHTML = "";
      a2aStates.forEach(function(st){
        var n = Number(counts[st] || 0);
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(st) + '</td>' +
          '<td style="color:var(--text-2)">' + fmtNum(n) + ' task' + (n === 1 ? "" : "s") + '</td>';
        if(tasksBody) tasksBody.appendChild(tr);
      });
      var tasksEmpty = $("#a2aTasksEmpty");
      if(tasksEmpty) tasksEmpty.style.display = "none";
      /* Skills: the feed's list in both states — the fixed six
         while disabled, the same list live while enabled. */
      var skills = Array.isArray(d.skills) ? d.skills : [];
      var skillsBody = $("#a2aSkills");
      if(skillsBody) skillsBody.innerHTML = "";
      skills.forEach(function(s){
        var tr = document.createElement("tr");
        tr.innerHTML =
          '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(s) + '</td>' +
          '<td style="color:var(--text-2)">' + escHtml(a2aSkillName(s)) + '</td>';
        if(skillsBody) skillsBody.appendChild(tr);
      });
      var skillsEmpty = $("#a2aSkillsEmpty");
      if(skillsEmpty) skillsEmpty.style.display = skills.length ? "none" : "block";
      var skillsPill = $("#a2aSkillsPill");
      if(skillsPill) skillsPill.textContent = enabled
        ? (skills.length ? fmtNum(skills.length) + " skills" : "No skills listed")
        : "Not live";
    }).catch(function(err){
      if(err && err.auth){
        /* Admin-scoped feed, no/invalid key: honest needs-key
           state, never a generic error and never stale rows
           presented as live data. */
        a2aNeedsKey = true;
        var authPill = $("#a2aPill");
        if(authPill){ authPill.className = "status-chip off"; authPill.innerHTML = '<span class="dot grey"></span>Needs key'; }
        var authDetail = $("#a2aDetail");
        if(authDetail) authDetail.innerHTML = '<p style="margin:0; font-size:13.5px; color:var(--text-2)">A2A status needs an admin gateway key — the <span class="mono" style="color:var(--text)">/api/a2a/status</span> feed is admin-scoped. Type your gateway key in the sidebar Operator key field, then press "Load with admin key" below. The key is read once and never stored.</p>';
        var authTasksBody = $("#a2aTasks");
        if(authTasksBody) authTasksBody.innerHTML = "";
        var authTasksEmpty = $("#a2aTasksEmpty");
        if(authTasksEmpty){
          authTasksEmpty.style.display = "block";
          authTasksEmpty.innerHTML = '<p style="color:var(--text-2); margin:0">Task counts are not live — the feed needs an admin key.</p>';
        }
        var authSkillsBody = $("#a2aSkills");
        if(authSkillsBody) authSkillsBody.innerHTML = "";
        var authSkillsEmpty = $("#a2aSkillsEmpty");
        if(authSkillsEmpty){
          authSkillsEmpty.style.display = "block";
          authSkillsEmpty.innerHTML = '<p style="color:var(--text-2); margin:0">Skills are not live — the feed needs an admin key.</p>';
        }
        var authSkillsPill = $("#a2aSkillsPill");
        if(authSkillsPill) authSkillsPill.textContent = "Not live";
        var authKeyCard = $("#a2aNeedsKey");
        if(authKeyCard) authKeyCard.style.display = "block";
        return;
      }
      a2aNeedsKey = false;
      /* Feed unanswered (or store unavailable): honest error,
         never zeros presented as data. */
      var pill = $("#a2aPill");
      if(pill){ pill.className = "status-chip off"; pill.innerHTML = '<span class="dot grey"></span>Could not load'; }
      var detail = $("#a2aDetail");
      if(detail) detail.innerHTML = (err && err.storeUnavailable)
        ? '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load A2A status — the task store is unavailable (the feed answered 503). Counts and skills below are not live data.</p>'
        : '<p style="margin:0; font-size:13.5px; color:var(--text-2)">Could not load A2A status — the <span class="mono" style="color:var(--text)">/api/a2a/status</span> feed did not answer. Counts and skills below are not live data.</p>';
      /* Clear any rows from an earlier successful load so stale data
         cannot linger under a failed refresh. */
      var tasksBody = $("#a2aTasks");
      if(tasksBody) tasksBody.innerHTML = "";
      var tasksEmpty = $("#a2aTasksEmpty");
      if(tasksEmpty){
        tasksEmpty.style.display = "block";
        tasksEmpty.innerHTML = '<p style="color:var(--text-2); margin:0">Task counts are not live — the feed did not answer.</p>';
      }
      var skillsBody = $("#a2aSkills");
      if(skillsBody) skillsBody.innerHTML = "";
      var skillsEmpty = $("#a2aSkillsEmpty");
      if(skillsEmpty){
        skillsEmpty.style.display = "block";
        skillsEmpty.innerHTML = '<p style="color:var(--text-2); margin:0">Skills are not live — the feed did not answer.</p>';
      }
      var skillsPill = $("#a2aSkillsPill");
      if(skillsPill) skillsPill.textContent = "Not live";
    });
  }
  var a2aBtn = $("#a2aRefreshBtn");
  if(a2aBtn){ a2aBtn.addEventListener("click", function(){ loadA2A(a2aKeyed); }); }
  var a2aLoadBtn = $("#a2aLoadBtn");
  if(a2aLoadBtn){ a2aLoadBtn.addEventListener("click", function(){ loadA2A(true); }); }
  setInterval(function(){
    var v = $("#view-a2a");
    /* Auto-refresh only while the last good load needed no key: a
       keyed load consumed the typed key (adminHeaders clears the
       field), so re-reading here would toast for a key every 5s
       and could never succeed — refresh a keyed load with the
       Refresh button and a freshly typed key instead. A refused
       (needs-key) load is not retried either. */
    if(v && v.classList.contains("on") && !a2aKeyed && !a2aNeedsKey) loadA2A(false);
  }, 5000);

  document.addEventListener("keydown", function(e){
    if((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k"){
      e.preventDefault(); var s = $("#globalSearch"); if(s) s.focus();
    }
  });

  /* Dashboard login (B3-04) wiring + first probe: with a password
     set and no session, a feed 401s and the overlay appears. */
  var dashLoginBtn = $("#dashLoginBtn");
  if(dashLoginBtn){ dashLoginBtn.addEventListener("click", dashAuthLogin); }
  var dashLoginPw = $("#dashLoginPw");
  if(dashLoginPw){ dashLoginPw.addEventListener("keydown", function(e){ if(e.key === "Enter"){ dashAuthLogin(); } }); }
  var dashSetupBtn = $("#dashSetupBtn");
  if(dashSetupBtn){ dashSetupBtn.addEventListener("click", dashAuthSetup); }
  var dashChangeBtn = $("#dashChangeBtn");
  if(dashChangeBtn){ dashChangeBtn.addEventListener("click", dashAuthChange); }
  var dashLogoutBtn = $("#dashLogoutBtn");
  if(dashLogoutBtn){ dashLogoutBtn.addEventListener("click", dashAuthLogout); }
  var quotaRefreshBtn = $("#quotaRefreshBtn");
  if(quotaRefreshBtn){ quotaRefreshBtn.addEventListener("click", function(){ loadQuotaIntelligence(false); }); }
  var quotaLoadBtn = $("#quotaLoadBtn");
  if(quotaLoadBtn){ quotaLoadBtn.addEventListener("click", function(){ loadQuotaIntelligence(true); }); }
  var quotaClearBtn = $("#quotaClearBtn");
  if(quotaClearBtn){ quotaClearBtn.addEventListener("click", function(){
    $("#quotaFreeTierOnly").checked = false;
    $("#quotaPoolId").value = "";
    $("#quotaKeyId").value = "";
    loadQuotaIntelligence(false);
  }); }

  /* ---------- A9.4 dashboard surfaces (DASH-4) ----------
     Seven surfaces wired to their REAL endpoints, each rendered only from
     the values the live handler chain returned:

       6. Operator accounts — GET/POST /api/operators and the per-account
          disable/enable/password writes (admin scope). Disabling or
          resetting ends that operator's dashboard sessions server-side.
          The login form names the operator (see dashAuthLogin above).
       7. Translators       — the live wire formats from GET /api/providers
          (auth-exempt), grouped into the openai <-> wire pairs in use.
       8. Compression       — GET /api/analytics/compression (admin scope)
          into the Analytics view's Compression card.
       9. A2A task controls — POST /a2a JSON-RPC: message/send, tasks/get,
          tasks/cancel, owner-scoped to the caller's gateway key.
      10. Price book        — GET /dashboard/prices (auth-exempt).
      11. Per-model latency — GET /api/telemetry/model-latency-stats
          (auth-exempt) into the Benchmark view's Per-model latency card.
      12. Resilience        — see the A9.4 §12 decision in the Resilience
          view: settings with no runtime backing stay unbuilt and are
          never offered as controls.

     Every admin-scoped load reads the sidebar operator key once per
     action through adminGetHeaders()/adminHeaders() (never stored, never
     hardcoded); a 401/403 shows the honest needs-key card, never a red
     error in every body. An empty feed reads as empty. */
  var opKeyed = false;
  function opKeyCard(show){ var c = $("#opKeyCard"); if(c) c.style.display = show ? "" : "none"; }
  function opMsg(id, text, isErr){
    var el = $(id); if(!el) return;
    if(text){ el.style.display = ""; el.textContent = text; el.style.color = isErr ? "var(--red)" : ""; }
    else { el.style.display = "none"; el.textContent = ""; }
  }
  function opLoadWith(headers){
    var opts = headers ? {headers: headers} : undefined;
    fetch("/api/operators", opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("needs-key"); e.needsKey = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      if(headers) opKeyed = true;
      opKeyCard(false);
      opMsg("#opCreateMsg", "");
      var list = (d && Array.isArray(d.operators)) ? d.operators : [];
      var body = $("#opListBody");
      if(body){
        body.innerHTML = "";
        list.forEach(function(o){
          var name = o && o.name ? String(o.name) : "";
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(name) + '</td>' +
            '<td>' + escHtml(o && o.role ? o.role : "—") + '</td>' +
            '<td>' + (o && o.disabled ? '<span class="pill flat">Disabled</span>' : '<span class="pill flat">Active</span>') + '</td>';
          var td = document.createElement("td");
          var dis = document.createElement("button");
          dis.type = "button"; dis.className = "btn small"; dis.style.marginRight = "6px";
          dis.textContent = (o && o.disabled) ? "Enable" : "Disable (revokes sessions)";
          dis.addEventListener("click", function(){ (o && o.disabled) ? opEnable(name, dis) : opDisable(name, dis); });
          td.appendChild(dis);
          var rst = document.createElement("button");
          rst.type = "button"; rst.className = "btn small";
          rst.textContent = "Reset password";
          rst.addEventListener("click", function(){ opReset(name, rst); });
          td.appendChild(rst);
          tr.appendChild(td);
          body.appendChild(tr);
        });
      }
      var empty = $("#opListEmpty");
      if(empty) empty.style.display = list.length ? "none" : "block";
      var meta = $("#opListMeta");
      if(meta) meta.textContent = list.length ? (fmtNum(list.length) + " operator account" + (list.length === 1 ? "" : "s")) : "No operator accounts yet";
    }).catch(function(err){
      if(err && err.needsKey){
        opKeyCard(true);
        var b = $("#opListBody"); if(b) b.innerHTML = "";
        var e2 = $("#opListEmpty");
        if(e2){ e2.style.display = "block"; e2.textContent = "Operator accounts are not live — the feed needs an admin gateway key."; }
        var m2 = $("#opListMeta"); if(m2) m2.textContent = "Needs key";
        opMsg("#opCreateMsg", "");
        return;
      }
      var b3 = $("#opListBody"); if(b3) b3.innerHTML = "";
      var e3 = $("#opListEmpty");
      if(e3){ e3.style.display = "block"; e3.textContent = "Could not load operator accounts — the feed did not answer."; }
      var m3 = $("#opListMeta"); if(m3) m3.textContent = "Feed did not answer";
    });
  }
  function opLoad(useKey){
    var headers = null;
    if(useKey){ headers = adminHeaders(); if(!headers) return; }
    else { headers = adminGetHeaders(); }
    opLoadWith(headers);
  }
  function opWrite(path, body, msgId, btn){
    var headers = adminHeaders(); if(!headers) return;
    if(btn) btn.disabled = true;
    fetch(path, {method: "POST", headers: headers, body: JSON.stringify(body)}).then(function(r){
      if(!r.ok) return r.json().catch(function(){ return {}; }).then(function(d){
        var m = d && d.error ? (typeof d.error === "string" ? d.error : d.error.message) : ("HTTP " + r.status);
        throw new Error(m);
      });
      return r.json();
    }).then(function(d){
      opMsg(msgId, "Done.", false);
      opLoadWith(headers);
      return d;
    }).catch(function(err){ opMsg(msgId, err && err.message ? err.message : "write failed", true); })
      .then(function(){ if(btn) btn.disabled = false; });
  }
  function opCreate(){
    var nameEl = $("#opCreateName");
    var roleEl = $("#opCreateRole");
    var pwEl = $("#opCreatePassword");
    var name = nameEl ? nameEl.value.trim() : "";
    var role = roleEl ? roleEl.value : "";
    var pw = pwEl ? pwEl.value : "";
    if(pwEl) pwEl.value = "";
    if(!name || !pw){ opMsg("#opCreateMsg", "Operator name and password are required.", true); return; }
    opWrite("/api/operators", {name: name, password: pw, role: role}, "#opCreateMsg", $("#opCreateBtn"));
  }
  function opDisable(name, btn){ opWrite("/api/operators/" + encodeURIComponent(name) + "/disable", {}, "#opListMsg", btn); }
  function opEnable(name, btn){ opWrite("/api/operators/" + encodeURIComponent(name) + "/enable", {}, "#opListMsg", btn); }
  function opReset(name, btn){
    var pw = window.prompt("New password for operator " + name + " (at least 12 characters):");
    if(!pw) return;
    opWrite("/api/operators/" + encodeURIComponent(name) + "/password", {password: pw}, "#opListMsg", btn);
  }

  /* ---------- 7. Translators ---------- */
  function loadTranslators(){
    fetch("/api/providers").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var provs = (d && Array.isArray(d.providers)) ? d.providers : [];
      var byWire = {};
      provs.forEach(function(p){
        var w = (p && p.wire_format) ? String(p.wire_format) : "openai";
        if(!byWire[w]) byWire[w] = [];
        byWire[w].push((p && (p.name || p.id)) ? String(p.name || p.id) : "?");
      });
      var wires = Object.keys(byWire).sort();
      var fbody = $("#trFormatBody");
      if(fbody){
        fbody.innerHTML = "";
        wires.forEach(function(w){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px; font-weight:600">' + escHtml(w) + '</td>' +
            '<td class="num">' + fmtNum(byWire[w].length) + '</td>' +
            '<td style="color:var(--text-2); font-size:12.5px">' + escHtml(byWire[w].join(", ")) + '</td>';
          fbody.appendChild(tr);
        });
      }
      var fempty = $("#trFormatEmpty");
      if(fempty) fempty.style.display = wires.length ? "none" : "block";
      var fmeta = $("#trFormatMeta");
      if(fmeta) fmeta.textContent = wires.length ? (fmtNum(wires.length) + " wire format" + (wires.length === 1 ? "" : "s") + " in use") : "No providers configured";
      /* Every non-canonical wire present implies the openai <-> wire pair:
         the openai request translated in, the provider wire translated
         back. Status comes from the live provider set. */
      var canonical = "openai";
      var pairs = wires.filter(function(w){ return w !== canonical; });
      var pbody = $("#trPairBody");
      if(pbody){
        pbody.innerHTML = "";
        pairs.forEach(function(w){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(canonical + " \u2192 " + w) + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(w + " \u2192 " + canonical) + '</td>' +
            '<td><span class="pill flat">Active</span></td>' +
            '<td class="num">' + fmtNum(byWire[w].length) + '</td>';
          pbody.appendChild(tr);
        });
      }
      var pempty = $("#trPairEmpty");
      if(pempty) pempty.style.display = pairs.length ? "none" : "block";
      var pmeta = $("#trPairMeta");
      if(pmeta) pmeta.textContent = pairs.length ? (fmtNum(pairs.length) + " translation pair" + (pairs.length === 1 ? "" : "s") + " in use") : "No cross-wire translation in use";
    }).catch(function(){
      var fbody = $("#trFormatBody"); if(fbody) fbody.innerHTML = "";
      var fempty = $("#trFormatEmpty");
      if(fempty){ fempty.style.display = "block"; fempty.textContent = "Could not load the live provider feed — the wire formats are unavailable right now."; }
      var pbody = $("#trPairBody"); if(pbody) pbody.innerHTML = "";
      var pempty = $("#trPairEmpty"); if(pempty) pempty.style.display = "block";
      var fmeta = $("#trFormatMeta"); if(fmeta) fmeta.textContent = "Feed did not answer";
    });
  }

  /* ---------- 8. Compression analytics (A9.4 item 8) ----------
     Its own view, not an Overview summary line: GET
     /api/analytics/compression is admin-scoped, so the load reads the
     sidebar operator key once per action (adminGetHeaders on the
     window/Refresh load, adminHeaders on the keyed Load) and a 401/403
     shows the view's key card, never a red error. The totals and the
     per-provider breakdown come from the feed; an empty window reads
     as empty. */
  var caCompKeyed = false;
  function caCompKeyCard(show){ var c = $("#caCompKeyCard"); if(c) c.style.display = show ? "" : "none"; }
  function loadCompressionAnalytics(useKey){
    var headers = null;
    if(useKey){ headers = adminHeaders(); if(!headers) return; }
    else { headers = adminGetHeaders(); }
    var opts = headers ? {headers: headers} : undefined;
    var winEl = $("#caCompWindow");
    var win = winEl ? winEl.value : "day";
    fetch("/api/analytics/compression?window=" + encodeURIComponent(win), opts).then(function(r){
      if(r.status === 401 || r.status === 403){ var e = new Error("needs-key"); e.needsKey = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      if(headers) caCompKeyed = true;
      caCompKeyCard(false);
      var rows = (d && Array.isArray(d.by_provider)) ? d.by_provider : [];
      $("#caCompRequests").textContent = (d && d.has_data) ? fmtNum(d.requests_with_compression || 0) : "\u2014";
      $("#caCompBefore").textContent = (d && d.has_data) ? fmtNum(d.prompt_before_tokens || 0) : "\u2014";
      $("#caCompSaved").textContent = (d && d.has_data) ? fmtNum(d.tokens_saved || 0) : "\u2014";
      $("#caCompRate").textContent = (d && d.has_data) ? ((100 * Number(d.saving_rate || 0)).toFixed(1) + "%") : "\u2014";
      var body = $("#caCompBody");
      if(body){
        body.innerHTML = "";
        rows.forEach(function(row){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(row && row.provider ? row.provider : "\u2014") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row && row.requests ? row.requests : 0) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row && row.prompt_before_tokens ? row.prompt_before_tokens : 0) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(row && row.tokens_saved ? row.tokens_saved : 0) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (100 * Number(row && row.saving_rate ? row.saving_rate : 0)).toFixed(1) + '%' + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#caCompEmpty");
      if(empty) empty.style.display = rows.length ? "none" : "block";
      var note = $("#caCompNote");
      if(note) note.textContent = (d && d.note) ? d.note : (rows.length ? "Savings are the share of the prompt compression removed in this window." : "");
    }).catch(function(err){
      if(err && err.needsKey){
        caCompKeyCard(true);
        var b = $("#caCompBody"); if(b) b.innerHTML = "";
        var e2 = $("#caCompEmpty");
        if(e2){ e2.style.display = "block"; e2.textContent = "Compression analytics are not live \u2014 the feed needs an admin gateway key."; }
        var n2 = $("#caCompNote"); if(n2) n2.textContent = "";
        return;
      }
      var b3 = $("#caCompBody"); if(b3) b3.innerHTML = "";
      var e3 = $("#caCompEmpty");
      if(e3){ e3.style.display = "block"; e3.textContent = "Could not load compression analytics \u2014 the feed did not answer."; }
      var n3 = $("#caCompNote"); if(n3) n3.textContent = "";
    });
  }

  /* ---------- 10. Price book ---------- */
  function pbUsd(v){
    if(v === null || v === undefined) return "—";
    return "$" + Number(v).toFixed(4);
  }
  function loadPrices(){
    fetch("/dashboard/prices").then(function(r){ if(!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then(function(d){
      var rows = (d && Array.isArray(d.prices)) ? d.prices : [];
      var body = $("#pbBody");
      if(body){
        body.innerHTML = "";
        rows.forEach(function(p){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(p && p.provider ? p.provider : "—") + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(p && p.model ? p.model : "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + pbUsd(p && p.input_usd_per_1m) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + pbUsd(p && p.output_usd_per_1m) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + pbUsd(p && p.cached_input_usd_per_1m) + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + pbUsd(p && p.blended_usd_per_1m) + '</td>' +
            '<td style="color:var(--text-2); font-size:12.5px">' + escHtml(p && p.source ? p.source : "—") + (p && p.model_level ? " · model-level" : "") + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#pbEmpty");
      if(empty) empty.style.display = rows.length ? "none" : "block";
      var meta = $("#pbMeta");
      if(meta) meta.textContent = rows.length ? (fmtNum(rows.length) + " priced row" + (rows.length === 1 ? "" : "s") + (d && d.has_price_file ? " · price file: " + fmtNum(d.price_file_models || 0) + " models" : "")) : "No prices configured";
    }).catch(function(){
      var body = $("#pbBody"); if(body) body.innerHTML = "";
      var empty = $("#pbEmpty");
      if(empty){ empty.style.display = "block"; empty.textContent = "Could not load the price book — the feed did not answer."; }
    });
  }

  /* ---------- 11. Per-model latency ---------- */
  function loadModelLatency(){
    fetch("/api/telemetry/model-latency-stats").then(function(r){
      if(r.status === 503){ var e = new Error("telemetry off"); e.telemetryOff = true; throw e; }
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(d){
      var rows = (d && Array.isArray(d.model_latency_stats)) ? d.model_latency_stats : [];
      var body = $("#mlBody");
      if(body){
        body.innerHTML = "";
        rows.forEach(function(s){
          var tr = document.createElement("tr");
          tr.innerHTML =
            '<td class="mono" style="font-size:12.5px">' + escHtml(s && s.provider ? s.provider : "—") + '</td>' +
            '<td class="mono" style="font-size:12.5px">' + escHtml(s && s.model ? s.model : "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (s && s.p50_ms != null ? Number(s.p50_ms).toFixed(1) : "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (s && s.p95_ms != null ? Number(s.p95_ms).toFixed(1) : "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + (s && s.p99_ms != null ? Number(s.p99_ms).toFixed(1) : "—") + '</td>' +
            '<td class="num mono" style="font-size:12.5px">' + fmtNum(s && s.samples ? s.samples : 0) + '</td>';
          body.appendChild(tr);
        });
      }
      var empty = $("#mlEmpty");
      if(empty) empty.style.display = rows.length ? "none" : "block";
      var meta = $("#mlMeta");
      if(meta) meta.textContent = rows.length ? (fmtNum(rows.length) + " model row" + (rows.length === 1 ? "" : "s")) : "No recorded samples";
      var note = $("#mlNote");
      if(note){ note.style.display = "none"; note.textContent = ""; }
    }).catch(function(err){
      var body = $("#mlBody"); if(body) body.innerHTML = "";
      var empty = $("#mlEmpty");
      var meta = $("#mlMeta");
      if(err && err.telemetryOff){
        if(empty){ empty.style.display = "none"; empty.textContent = "No latency data yet — percentiles appear here once the request path has recorded samples."; }
        var note = $("#mlNote");
        if(note){ note.style.display = ""; note.textContent = "Metrics are not enabled on this router (the feed answered 503) — no latency percentiles are recorded."; }
        if(meta) meta.textContent = "Metrics not enabled";
        return;
      }
      if(empty){ empty.style.display = "block"; empty.textContent = "Could not load per-model latency — the feed did not answer."; }
      if(meta) meta.textContent = "Feed did not answer";
    });
  }

  /* ---------- 9. A2A task controls (POST /a2a JSON-RPC) ---------- */
  function a2aRpc(method, params, btn){
    var headers = adminHeaders(); if(!headers) return;
    if(btn) btn.disabled = true;
    fetch("/a2a", {method: "POST", headers: headers, body: JSON.stringify({jsonrpc: "2.0", id: 1, method: method, params: params})}).then(function(r){
      if(!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function(env){
      if(env && env.error) throw new Error(env.error.message || ("JSON-RPC error " + env.error.code));
      return env && env.result ? env.result : {};
    }).then(function(res){
      var out = $("#a2aTaskOut");
      if(out){ out.style.display = "block"; out.textContent = JSON.stringify(res, null, 2); }
      toast(method + " done");
      return res;
    }).catch(function(err){
      var out = $("#a2aTaskOut");
      if(out){ out.style.display = "block"; out.textContent = method + " failed: " + (err && err.message ? err.message : "request failed"); }
    }).then(function(){ if(btn) btn.disabled = false; });
  }
  function a2aSubmitTask(){
    var el = $("#a2aSubmitText");
    var text = el ? el.value.trim() : "";
    if(el) el.value = "";
    if(!text){ toast("Type a message first."); return; }
    a2aRpc("message/send", {messages: [{role: "user", content: text}]}, $("#a2aSubmitBtn"));
  }
  function a2aInspectTask(){
    var el = $("#a2aInspectId");
    var id = el ? el.value.trim() : "";
    if(!id){ toast("Type a task id first."); return; }
    a2aRpc("tasks/get", {taskId: id}, $("#a2aInspectBtn"));
  }
  function a2aCancelTask(){
    var el = $("#a2aInspectId");
    var id = el ? el.value.trim() : "";
    if(!id){ toast("Type a task id first."); return; }
    a2aRpc("tasks/cancel", {taskId: id}, $("#a2aCancelBtn"));
  }

  /* ---------- A9.4 wiring ---------- */
  var opListBtn = $("#opListBtn"); if(opListBtn){ opListBtn.addEventListener("click", function(){ opLoad(false); }); }
  var opLoadBtnEl = $("#opLoadBtn"); if(opLoadBtnEl){ opLoadBtnEl.addEventListener("click", function(){ opLoad(true); }); }
  var opCreateBtnEl = $("#opCreateBtn"); if(opCreateBtnEl){ opCreateBtnEl.addEventListener("click", opCreate); }
  var trRefreshBtnEl = $("#trRefreshBtn"); if(trRefreshBtnEl){ trRefreshBtnEl.addEventListener("click", loadTranslators); }
  var pbRefreshBtnEl = $("#pbRefreshBtn"); if(pbRefreshBtnEl){ pbRefreshBtnEl.addEventListener("click", loadPrices); }
  var mlRefreshBtnEl = $("#mlRefreshBtn"); if(mlRefreshBtnEl){ mlRefreshBtnEl.addEventListener("click", loadModelLatency); }
  var caCompRefreshBtnEl = $("#caCompRefreshBtn"); if(caCompRefreshBtnEl){ caCompRefreshBtnEl.addEventListener("click", function(){ loadCompressionAnalytics(caCompKeyed); }); }
  var caCompLoadBtnEl = $("#caCompLoadBtn"); if(caCompLoadBtnEl){ caCompLoadBtnEl.addEventListener("click", function(){ loadCompressionAnalytics(true); }); }
  var caCompWindowEl = $("#caCompWindow"); if(caCompWindowEl){ caCompWindowEl.addEventListener("change", function(){ loadCompressionAnalytics(caCompKeyed); }); }
  var a2aSubmitBtnEl = $("#a2aSubmitBtn"); if(a2aSubmitBtnEl){ a2aSubmitBtnEl.addEventListener("click", a2aSubmitTask); }
  var a2aInspectBtnEl2 = $("#a2aInspectBtn"); if(a2aInspectBtnEl2){ a2aInspectBtnEl2.addEventListener("click", a2aInspectTask); }
  var a2aCancelBtnEl = $("#a2aCancelBtn"); if(a2aCancelBtnEl){ a2aCancelBtnEl.addEventListener("click", a2aCancelTask); }

  dashAuthProbe();
})();
