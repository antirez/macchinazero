-- Build direct history even on sites that already migrated their unread
-- sets. The existing inbox determines membership, including self-reply
-- exclusions. Never turn a previously read reply into a new alert.
local call, p = redis.call, ARGV[1]
local progress = p..'inbox:direct:upgrade'
local before = call('GET',progress) or '+inf'
if before == 'done' then return 'done' end
local batch = call('ZREVRANGEBYSCORE',p..'comments',before,'-inf','WITHSCORES','LIMIT',0,128)
for i=1,#batch,2 do
    local id, seq = batch[i], batch[i+1]
    local item = p..'i:'..id
    local parent = call('HGET',item,'parent')
    local root = call('HGET',item,'root')
    local status = root and call('HGET',p..'i:'..root,'status')
    local recipient = parent and call('HGET',p..'i:'..parent,'author')
    -- Replies in a merge will become visible again under the new story.
    local gone = status == 'removed' or status == 'deleted'
    if gone then call('ZREM',p..'comments',id) end
    if recipient then
        local old = p..'unread:'..recipient
        if gone then
            call('ZREM',p..'replies:'..recipient,id)
        elseif parent ~= root and call('ZSCORE',p..'replies:'..recipient,id) then
            call('ZADD',p..'direct:'..recipient,seq,id)
            if call('SISMEMBER',old,id) == 1 then
                call('ZADD',p..'alerts:'..recipient,seq,id)
            end
        end
        call('SREM',old,id)
    end
end
local next = #batch == 256 and '('..batch[#batch] or 'done'
call('SET',progress,next)
return next
