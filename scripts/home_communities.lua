-- The caller supplies three draws, then up to 32 shuffled subscriptions.
-- Read the existing indexes without triggering a rank refresh per community.
local p, cutoff, now = ARGV[1], tonumber(ARGV[2]), tonumber(ARGV[3])
local weights = {4, 2, 1}

local function eligible(id, sub)
    local posted, status, off, source = unpack(redis.call('HMGET', p..'i:'..id, 'time', 'status', 'off_top', 'sub'))
    posted = tonumber(posted)
    if posted and posted <= cutoff then return false, true end
    return posted and posted <= now and status == 'live' and not off and source == sub
end

local function pick(sub, draw)
    local recent = redis.call('ZREVRANGE', p..'new:'..sub, 0, 2)
    if #recent == 0 then return end
    local newest
    for _, id in ipairs(recent) do
        local ok, expired = eligible(id, sub)
        if expired then return end -- Everything else is older.
        if ok then
            newest = id
            break
        end
    end

    -- At most eight tickets. A Top story never gets a second entry for New.
    local tickets = {}
    for rank, id in ipairs(redis.call('ZREVRANGE', p..'top:'..sub, 0, 2)) do
        if id == newest or eligible(id, sub) then
            if id == newest then newest = nil end
            for j = 1, weights[rank] do tickets[#tickets+1] = id end
        end
    end
    if newest then tickets[#tickets+1] = newest end
    if #tickets > 0 then return tickets[1 + draw % #tickets] end
end

local ids = {}
for i = 7, #ARGV do
    local id = pick(ARGV[i], tonumber(ARGV[4+#ids]))
    if id then
        ids[#ids+1] = id
        if #ids == 3 then break end
    end
end
return ids
