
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
  $$("#mbTabs [role="tab"]").forEach(function(t){
