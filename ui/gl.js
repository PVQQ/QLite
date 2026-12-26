(function(){
 __APP__
 return {
  name:'QLite',
  render:function(h){return h('div')},
  mounted:function(){
   this.qDispose=mount(this.$el,function(name,args){
    return window.$request('call',[window.$getCookie('Admin-Token')||'', 'q-lite',name,args],29000,false);
   },this.$i18n&&this.$i18n.locale||document.documentElement.lang,false,true);
  },
  beforeDestroy:function(){if(this.qDispose)this.qDispose()}
 };
})()
