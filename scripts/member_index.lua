-- Existing accounts predate the member sequence. The operator supplies
-- names from an offline snapshot or a privileged key enumeration.
local p, name = ARGV[1], ARGV[2]
local user = p..'u:'..name
if redis.call('HGET',user,'created') then
    local serial = redis.call('HGET',user,'serial')
    if not serial then
        serial = redis.call('INCR',p..'member-seq')
        redis.call('HSET',user,'serial',serial)
    end
    redis.call('ZADD',p..'members',serial,name)
    redis.call('ZADD',p..'usernames',0,name)
    if redis.call('HGET',user,'founder') == '1' then
        redis.call('ZADD',p..'site-founders',redis.call('HGET',user,'created'),name)
    end
end
return 'ok'
