-- A mention, a subscription and a direct reply can all refer to the
-- same publication. Keep one receipt, including through edits and hides.
local function setMentions(p,id,root,author,seq,names,restoring)
    local call,item = redis.call,p..'i:'..id
    local previous = call('HGET',item,'mentions')
    if not previous and (not names or names == '') then return end
    local unread = {}
    if restoring then
        for name in string.gmatch(call('HGET',item,'hidden_mentions') or '', '%S+') do unread[name] = true end
        call('HDEL',item,'hidden_mentions')
    end
    local verified,keep = {},{}
    for name in string.gmatch(names or '', '%S+') do
        if call('HEXISTS',p..'u:'..name,'created') == 1 then
            verified[#verified+1],keep[name] = name,true
            if name ~= author and call('ZADD',p..'mentions:'..name,seq,id) == 1
                and (not restoring or unread[name]) then
                call('ZADD',p..'alerts:'..name,seq,id)
            end
        end
    end
    for name in string.gmatch(previous or '', '%S+') do
        if not keep[name] then
            call('ZREM',p..'mentions:'..name,id)
            if not call('ZSCORE',p..'direct:'..name,id) and not call('ZSCORE',p..'notices:'..name..':'..root,id) then
                call('ZREM',p..'alerts:'..name,id)
            end
        end
    end
    if #verified > 0 then call('HSET',item,'mentions',table.concat(verified,' '))
    else call('HDEL',item,'mentions') end
end

local function removeMentions(p,id,hiding)
    local call,item = redis.call,p..'i:'..id
    local names = call('HGET',item,'mentions')
    if not names then return end
    local unread = {}
    for name in string.gmatch(names,'%S+') do
        call('ZREM',p..'mentions:'..name,id)
        if call('ZREM',p..'alerts:'..name,id) == 1 and hiding then unread[#unread+1]=name end
    end
    if not hiding then call('HDEL',item,'mentions','hidden_mentions')
    elseif #unread > 0 then call('HSET',item,'hidden_mentions',table.concat(unread,' ')) end
end

-- Reverse membership is ordered by name so a busy thread can resume in
-- bounded batches even when readers subscribe or unsubscribe between them.
-- A reader's per-story set contains only outstanding subscription receipts.
local function subscriptionBatch(p,job,queued)
    local call = redis.call
    local op,root,id,seq,after = unpack(job)
    if op == 'unsubscribe' then
        local key = p..'notices:'..id..':'..root
        local ids = call('ZRANGEBYSCORE',key,'-inf',seq,'LIMIT',0,128)
        for _,cid in ipairs(ids) do
            call('ZREM',key,cid)
            if not call('ZSCORE',p..'mentions:'..id,cid) then call('ZREM',p..'alerts:'..id,cid) end
        end
        return #ids == 128
    end
    local names = call('ZRANGEBYLEX',p..'watchers:'..root,after,'+','LIMIT',0,65)
    local author = call('HGET',p..'i:'..id,'author')
    local reads = p..'i:'..id..':early-reads'
    for i=1,math.min(#names,64) do
        local name = names[i]
        local key = p..'notices:'..name..':'..root
        local alerts = p..'alerts:'..name
        if op == 'publish' then
            local since = call('ZSCORE',p..'subscriptions:'..name,root)
            if since and tonumber(since) < tonumber(seq) and author and author ~= name
                and (not queued or call('SISMEMBER',reads,name) == 0) then
                call('ZADD',key,seq,id)
                call('ZADD',alerts,seq,id)
            end
        elseif call('ZSCORE',key,id) then
            if op == 'restore' then
                call('ZADD',alerts,seq,id)
            else
                if not call('ZSCORE',p..'mentions:'..name,id) then call('ZREM',alerts,id) end
                if op ~= 'hide' then call('ZREM',key,id) end
            end
        end
    end
    if #names <= 64 then
        if queued and op == 'publish' then call('DEL',reads) end
        return false
    end
    job[5] = '('..names[64]
    return true
end

-- Preserve event order across concurrent writers, including hide/restore.
-- A bulk purge or merge spends at most one batch on inline delivery.
local delivered = false
local function notifySubscribers(p,op,root,id,seq)
    local call,queue = redis.call,p..'subscription-events'
    if op ~= 'unsubscribe' and call('EXISTS',p..'watchers:'..root) == 0 then return end
    local job = {op,root,id,seq or 0,'-'}
    if not delivered and call('LLEN',queue) == 0 then
        delivered = true
        if not subscriptionBatch(p,job) then return end
    end
    -- Only deferred publications need to track mentions read before delivery.
    -- An empty member keeps the set alive until the last batch.
    if op == 'publish' then call('SADD',p..'i:'..id..':early-reads','') end
    call('RPUSH',queue,cjson.encode(job))
end

-- One position per comment, ordered by its own publication or its newest
-- incoming reply. Only signed comments have an owner to index. A person
-- replying to themselves gets a new row, never a duplicate in the old one.
local function trackComment(p,id,author,seq,parent,recipient)
    if author and redis.call('HEXISTS',p..'u:'..author,'created') == 1 then
        redis.call('ZADD',p..'activity:'..author,'GT',seq,id)
    end
    if recipient then
        redis.call('ZADD',p..'answers:'..parent,seq,id)
        redis.call('ZADD',p..'activity:'..recipient,'GT',seq,parent)
    end
end

-- Publishing and unhiding a comment use the same indexes. Restoring the
-- original sequence preserves chronology and the reader's subscription cutoff.
local function indexComment(p,id,root,parent,sub,author,seq,unread,restored)
    local call = redis.call
    local function add(key) call('ZADD',p..key,seq,id) end
    call('HINCRBY',p..'i:'..root,'count',1)
    add(feedKey('comments',sub))
    if parent == root then
        add('responses:'..root)
        notifySubscribers(p,restored and 'restore' or 'publish',root,id,seq)
    end
    local recipient = call('HGET',p..'i:'..parent,'author')
    local direct
    if recipient and recipient ~= author and call('HGET',p..'u:'..recipient,'created') then
        add('replies:'..recipient)
        if parent ~= root then
            direct = recipient
            add('direct:'..recipient)
            if unread then add('alerts:'..recipient) end
        end
    end
    trackComment(p,id,author,seq,parent,direct)
    invalidateItem(p,sub,root,false)
end

-- Remove a reply from public feeds and inboxes together, whether it was hidden,
-- erased by its author or removed with the surrounding discussion.
local function removeReply(p,sub,parent,id,hiding)
    removeMentions(p,id,hiding)
    local comments = p..feedKey('comments',sub)
    redis.call('ZREM',comments,id)
    local author,root = unpack(redis.call('HMGET',p..'i:'..id,'author','root'))
    -- Keep a placeholder while the member still has replies to read.
    if author and redis.call('ZCARD',p..'answers:'..id) == 0 then
        redis.call('ZREM',p..'activity:'..author,id)
    end
    if not parent then return end
    -- Hidden comments have left the public index but can still have receipts.
    if parent == root then
        redis.call('ZREM',p..'responses:'..parent,id)
        notifySubscribers(p,hiding and 'hide' or 'remove',parent,id)
    end
    local recipient = redis.call('HGET',p..'i:'..parent,'author')
    if not recipient then return end
    redis.call('ZREM',p..'replies:'..recipient,id)
    redis.call('ZREM',p..'direct:'..recipient,id)
    if redis.call('ZREM',p..'alerts:'..recipient,id) == 1 and hiding then
        redis.call('HSET',p..'i:'..id,'hidden_unread',1)
    end
    local answers = p..'answers:'..parent
    if redis.call('ZREM',answers,id) == 0 then return end
    local latest = redis.call('ZREVRANGE',answers,0,0,'WITHSCORES')[2]
    local seq = latest or redis.call('ZSCORE',comments,parent)
    if seq then
        -- Never recreate the index of a departing member during erasure.
        redis.call('ZADD',p..'activity:'..recipient,'XX',seq,parent)
    else
        redis.call('ZREM',p..'activity:'..recipient,parent)
    end
end
