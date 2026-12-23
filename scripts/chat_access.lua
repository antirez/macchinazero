-- On the site database, recheck Home eligibility for every operation.
local p,name,revision = unpack(ARGV)
local call,now = redis.call,tonumber(redis.call('TIME')[1])
if not call('HGET',p..'u:'..name,'created') or barred(p,name,'',now) then return {} end
local rev = call('HGET',p..'feed-revisions','chat') or '0'
if revision == '-' or revision == rev then return {rev} end
return {rev,call('ZRANGEBYSCORE',p..'chat:news','('..(now-3600),'+inf','WITHSCORES')}
