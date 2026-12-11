-- Once a story is removed its thread is frozen. Clear outstanding alerts
-- in bounded batches, preserving the existing thread positions for audit.
local p, id = ARGV[1], ARGV[2]
local call = redis.call
local story = p..'i:'..id
if not call('ZSCORE',p..'purge',id) then return 'done' end
local offset = tonumber(call('HGET',story,'purged') or 0)
local batch = call('ZRANGE',p..'thread:'..id,offset,offset+127)
for _,cid in ipairs(batch) do
    local parent = call('HGET',p..'i:'..cid,'parent')
    call('ZREM',p..'comments',cid)
    if parent then
        local recipient = call('HGET',p..'i:'..parent,'author')
        if recipient then
            call('ZREM',p..'replies:'..recipient,cid)
            call('ZREM',p..'alerts:'..recipient,cid)
        end
    end
end
if #batch == 128 then
    call('HSET',story,'purged',offset+#batch)
    return 'more'
end
call('HDEL',story,'purged')
call('ZREM',p..'purge',id)
return 'done'
