-- Keep creator credit available independently of a later resignation.
-- Read existing communities in batches once, never on a page request.
local p,call = ARGV[1],redis.call
local key = p..'creator:upgrade'
local offset = call('GET',key) or '0'
if offset == 'done' then return offset end
local function remember(sub)
    local name = call('LINDEX',p..'founders:'..sub,0)
    if name and call('HEXISTS',p..'u:'..name,'created') == 1 then
        call('HSET',p..'u:'..name,'creator:'..sub,1)
    end
end
if offset == '0' then
    for _,sub in ipairs(call('ZRANGE',p..'proposals',0,99)) do remember(sub) end
end
local subs = call('ZRANGE',p..'subs',offset,tonumber(offset)+63)
for _,sub in ipairs(subs) do remember(sub) end
local next = #subs == 64 and tostring(tonumber(offset)+64) or 'done'
call('SET',key,next)
return next
