-- On the site database, recheck Home eligibility for every operation.
local p,name,revision = unpack(ARGV)
local call,now = redis.call,tonumber(redis.call('TIME')[1])
if not call('HGET',p..'u:'..name,'created') or barred(p,name,'',now) then return {} end
local untilTime = call('GET',p..'chat-ban:'..name)
if untilTime then return {'banned',untilTime} end
local pass = call('GET',p..'chat-pass:'..name) or 0
local rev = call('HGET',p..'feed-revisions','chat') or '0'
local poll = p..'chat-ballot'
local ballot = false
if revision~='-' and call('EXISTS',poll)==1 then
    ballot = call('HMGET',poll,'id','target','source','start','ends','yes','need','passed','v:'..name)
end
if revision == '-' or revision == rev then return {rev,pass,ballot} end
return {rev,pass,ballot,call('ZRANGEBYSCORE',p..'chat:news','('..(now-3600),'+inf','WITHSCORES')}
