-- Return the cursor, batch end and live story IDs across all communities.
-- Another worker may have finished this batch while Go read the shards.
local p, call = ARGV[1], redis.call
local progress = p..'upgrade:domains'
local cursor = call('GET',progress) or '0'
if cursor == 'done' then return {} end
if ARGV[2] == cursor then
    for i=4,#ARGV,2 do
        local id = ARGV[i]
        local item = p..'i:'..id
        if call('HGET',item,'status') == 'live' then
            indexDomain(p,id,call('HGET',item,'seq'),ARGV[i+1])
        end
    end
    cursor = ARGV[3]
    call('SET',progress,cursor)
end
local last = tonumber(call('GET',p..'seq') or 0)
local start = tonumber(cursor)
if start >= last then
    call('SET',progress,'done')
    return {}
end
local stop = math.min(start+128,last)
local batch = {start,stop}
for n=start+1,stop do
    local id = tostring(n)
    local item = p..'i:'..id
    if call('HGET',item,'root') == id and call('HGET',item,'status') == 'live' then
        batch[#batch+1] = n
    end
end
return batch
