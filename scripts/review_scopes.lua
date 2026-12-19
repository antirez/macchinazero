local p = ARGV[1]
local ids = redis.call('ZRANGE',p..'check',ARGV[2],ARGV[3])
local subs = {}
for _,id in ipairs(ids) do
    local sub = redis.call('HGET',p..'i:'..id,'sub')
    if sub then subs[#subs+1] = sub end
end
return subs
