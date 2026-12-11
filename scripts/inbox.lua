-- Remove a reply from every inbox view together, whether it was hidden,
-- erased by its author or removed with the surrounding discussion.
local function removeReply(p,parent,id)
    if not parent then return end
    local recipient = redis.call('HGET',p..'i:'..parent,'author')
    if not recipient then return end
    redis.call('ZREM',p..'replies:'..recipient,id)
    redis.call('ZREM',p..'direct:'..recipient,id)
    redis.call('ZREM',p..'alerts:'..recipient,id)
end
