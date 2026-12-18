-- The author index mixes stories and comments. Walk it from the newest
-- entry and stop as soon as one page of the requested kind is full.
local p, name, kind, start, size = unpack(ARGV)
local call, stories = redis.call, kind == 'stories'
local skip, limit = tonumber(start), tonumber(size)
local ids, offset = {}, 0
while true do
    local batch = call('ZREVRANGE',p..'by:'..name,offset,offset+127)
    for _,id in ipairs(batch) do
        if (call('HGET',p..'i:'..id,'root') == id) == stories then
            if skip > 0 then
                skip = skip-1
            else
                ids[#ids+1] = id
                if #ids == limit then return ids end
            end
        end
    end
    if #batch < 128 then return ids end
    offset = offset+128
end
