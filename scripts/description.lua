-- Check the role and the displayed text again at the time of the write.
local p,now,user,sub,previous,text = unpack(ARGV)
local call = redis.call
local actor, key = p..'u:'..user, p..'descriptions'
if sub == '' or not call('ZSCORE',p..'subs',sub) then return '!Unknown community.' end
if not call('HGET',actor,'created') or not moderates(actor,sub) then
    return '!Only community moderators can edit the description.'
end
if barred(p,user,sub,now) then return restriction end
local current = call('HGET',key,sub) or ''
if current == text then return 'ok' end
if current ~= previous then return '!The description changed. Reload before editing it again.' end
if text == '' then
    call('HDEL',key,sub)
else
    call('HSET',key,sub,text)
end
logDecision(p,sub,now,user,'description',0)
return 'ok'
