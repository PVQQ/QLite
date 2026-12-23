'use strict';
'require view';
'require rpc';
__APP__
return view.extend({
 render:function(){
  var host=E('div');
  var state=rpc.declare({object:'q-lite',method:'state',expect:{'':{}}});
  var action=rpc.declare({object:'q-lite',method:'action',params:['payload'],expect:{'':{}}});
  mount(host,function(name,args){return name==='state'?state():action(args.payload)},document.documentElement.lang||L.env.lang,!L.hasViewPermission());
  return host;
 },
 handleSave:null,handleSaveApply:null,handleReset:null
});
