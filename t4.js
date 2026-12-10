/* comment without em dash */
function mbOpenTab(mod){
  $$("#mbTabs [role="tab"]").forEach(function(t){
    var on = t.getAttribute("data-mb-tab") === mod;
  });
}
