-- Up to 32 subscriptions. Check only the head of each New feed, allowing
-- for a story kept off Top. Load bodies only for the three winners in Go.
local p, cutoff, now = ARGV[1], tonumber(ARGV[2]), tonumber(ARGV[3])
local candidates = {}
for i = 4, #ARGV do
    local sub = ARGV[i]
    for _, id in ipairs(redis.call('ZREVRANGE', p..'new:'..sub, 0, 2)) do
        local posted, seq, status, off = unpack(redis.call('HMGET', p..'i:'..id, 'time', 'seq', 'status', 'off_top'))
        posted = tonumber(posted)
        if posted and posted <= cutoff then break end
        if posted and posted <= now and seq and status == 'live' and not off then
            candidates[#candidates+1] = {id, tonumber(seq)}
            break
        end
    end
end
table.sort(candidates, function(a, b) return a[2] > b[2] end)
local ids = {}
for i = 1, math.min(3, #candidates) do ids[i] = candidates[i][1] end
return ids
