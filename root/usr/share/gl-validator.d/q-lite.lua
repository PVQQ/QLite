return {
 action = { payload = function(v) return type(v) == "string" and #v <= 32000 end }
}
