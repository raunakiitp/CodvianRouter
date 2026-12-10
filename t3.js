/* ---------- Modality bridge settings (G28) ----------
   Vision / Audio / Video tabs — sent once with the request. */
function mbOpenTab(mod){
  $$("#mbTabs [role="tab"]").forEach(function(t){
    var on = t.getAttribute("data-mb-tab") === mod;
  });
}
