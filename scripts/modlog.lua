-- Append inside the same script as the decision. Keep IDs, card categories
-- and durations, or the selected time zone. Never store reported text,
-- written explanations, reporters or copies of usernames.
local function logDecision(p,sub,now,actor,action,id,other)
    local call, key = redis.call, p..'modlog:'..sub
    local serial = call('HGET',p..'u:'..actor,'serial') or 0
    local seq = call('INCR',p..'modlog-seq')
    local row = table.concat({seq,now,serial,action,id,other or 0},':')
    call('ZADD',key,seq,row)
    call('ZREMRANGEBYRANK',key,0,-501)
end
