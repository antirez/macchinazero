-- On the site database, recheck Home eligibility for every operation.
local p,name,revision,op,target = unpack(ARGV)
local call,now = redis.call,tonumber(redis.call('TIME')[1])
if not call('HGET',p..'u:'..name,'created') or barred(p,name,'',now) then return {} end
local untilTime = call('GET',p..'chat-ban:'..name)
if untilTime then return {'banned',untilTime} end
local pass = call('GET',p..'chat-pass:'..name) or 0
local user,muted = p..'u:'..name,p..'chat-muted:'..name
if op=='mute' or op=='unmute' then
    local changed
    if op=='mute' then
        if target==name or not call('HGET',p..'u:'..target,'created') then return {'unavailable'} end
        if call('SCARD',muted)>=256 and call('SISMEMBER',muted,target)==0 then return {'limit'} end
        changed = call('SADD',muted,target)
    else
        changed = call('SREM',muted,target)
    end
    if changed==1 then call('HINCRBY',user,'chat-mute-rev',1) end
end
-- The private revision lets other tabs pick up changes without returning
-- the list every two seconds or invalidating anyone else's feed.
local rev = (call('HGET',p..'feed-revisions','chat') or '0')..':'..(call('HGET',user,'chat-mute-rev') or '0')
local poll = p..'chat-ballot'
local ballot = false
if revision~='-' and call('EXISTS',poll)==1 then
    ballot = call('HMGET',poll,'id','target','source','start','ends','yes','need','passed','v:'..name)
end
if revision == '-' or revision == rev then return {rev,pass,ballot} end
return {rev,pass,ballot,call('ZRANGE',p..'chat:news',-32,-1,'WITHSCORES'),call('SMEMBERS',muted)}
