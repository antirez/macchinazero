-- Run once before serving traffic. Each batch commits its own cursor.
-- The first upgrade skipped votes on large sites. Rebuild incomplete totals
-- separately so that a second pass can never add the same payment twice.
local call, p = redis.call, ARGV[1]
local progress = p..'spent:upgrade'
local pending = progress..':pending'
if call('HGET',progress,'version') ~= '2' then
    call('HSET',progress,'version',2,'phase','members','offset',0)
    call('HDEL',progress,'since')
end
local phase = call('HGET',progress,'phase')
if phase == 'done' then return phase end
local offset = tonumber(call('HGET',progress,'offset') or 0)

local function advance(next, cursor)
    call('HSET',progress,'phase',next,'offset',cursor)
    return 'more'
end

-- Accounts created after the ledger began can have a complete history
-- even without a welcome gift. An older receipt proves it was running.
local since = tonumber(call('HGET',progress,'since'))
local function receipts(name)
    local account = p..'u:'..name
    local created, partial, previous, tx = unpack(call('HMGET',account,'created','spent_partial','spent','tx'))
    if not created or (previous and not partial) then return end
    local rows = call('LRANGE',p..'transactions:'..name,0,ledgerLimit-1)
    local spent, votes, paid = 0, {}, {}
    local complete = since and tonumber(created) > since and #rows == tonumber(tx or 0)
    -- Process pending votes before their refunds, oldest first.
    for i=#rows,1,-1 do
        local seq, stamp, amount, reason, ref = string.match(rows[i], '^(%d+):(%d+):([%-0-9]+):%d+:([a-z%-]+):(.*)$')
        since = math.min(since or math.huge,tonumber(stamp))
        if seq == '1' and (reason == 'welcome' or reason == 'founder') then complete = true end
        if reason == 'up' or reason == 'down' then
            votes[ref] = -tonumber(amount)
        elseif reason == 'undo' or reason == 'refund' then
            votes[ref] = nil
            -- Old refunded votes could leave a settled record on the item.
            paid['vote:'..ref] = 'skip'
        else
            local cost = spentAmount(tonumber(amount),reason)
            spent = spent + cost
            if reason == 'story' or reason == 'comment' or reason == 'extension' then
                local key = 'post:'..ref
                paid[key] = (paid[key] or 0)+cost
            elseif reason == 'opened' then
                paid['sub:'..ref] = 'skip'
            end
        end
    end
    for id,cost in pairs(votes) do
        -- Still reversible. The normal settlement worker will count it.
        if not call('ZSCORE',p..'due',id..':'..name) then spent = spent + cost end
        paid['vote:'..id] = 'skip'
    end
    if complete and not partial then
        call('HSET',account,'spent',spent)
        return
    end

    -- Index only the retained references of incomplete accounts. This avoids
    -- re-reading up to 1,000 receipts for every surviving vote or publication.
    local fields = {'created',created,'total',spent}
    for ref,amount in pairs(paid) do
        fields[#fields+1] = ref
        fields[#fields+1] = amount
    end
    call('HSET',progress..':u:'..name,unpack(fields))
    call('RPUSH',pending,name)
end

if phase == 'members' then
    local rows = call('ZRANGEBYSCORE',p..'members','('..offset,'+inf','WITHSCORES','LIMIT',0,8)
    for i=1,#rows,2 do receipts(rows[i]) end
    if since then call('HSET',progress,'since',since) end
    if #rows == 16 then return advance('members',rows[#rows]) end
    return advance(call('EXISTS',pending) == 1 and 'subs' or 'finish',0)
end

if phase == 'finish' then
    -- Expired vote hashes and trimmed receipts can make a new reconstruction
    -- less complete than the original. Never lower the running counter.
    local names = call('LRANGE',pending,0,63)
    for _,name in ipairs(names) do
        local account, key = p..'u:'..name, progress..':u:'..name
        local recovered = tonumber(call('HGET',key,'total'))
        -- A failed batch may revisit a name that already finished.
        if recovered then
            local previous = tonumber(call('HGET',account,'spent') or 0)
            call('HSET',account,'spent',math.max(previous,recovered),'spent_partial',1)
            call('DEL',key)
        end
    end
    call('LTRIM',pending,#names,-1)
    if #names == 64 then return 'more' end
    call('HDEL',progress,'offset','since')
    call('HSET',progress,'phase','done')
    return 'done'
end

local function recover(name, stamp, ref, amount, position)
    local key = progress..':u:'..name
    local created, paid, total, through = unpack(call('HMGET',key,'created',ref,'total',phase))
    if not created or stamp < tonumber(created) or paid == 'skip' then return end
    -- Redis keeps earlier writes if a later command fails. Commit the last
    -- position with the subtotal so retrying the batch cannot add it twice.
    -- Each member can back a community once and cannot vote on their own post.
    if through and position <= tonumber(through) then return end
    -- story_paid includes all extensions, some of which may have aged
    -- out of the ledger separately from the original publication.
    amount = amount - tonumber(paid or 0)
    if amount > 0 then call('HSET',key,'total',tonumber(total)+amount,phase,position) end
end

if phase == 'subs' then
    local rows = call('ZRANGE',p..'subs',offset,offset+3,'WITHSCORES')
    for i=1,#rows,2 do
        local sub = rows[i]
        for _,name in ipairs(call('LRANGE',p..'founders:'..sub,0,100)) do
            recover(name,tonumber(rows[i+1]),'sub:'..sub,foundingCost,offset+(i+1)/2)
        end
    end
    if #rows == 8 then return advance('subs',offset+4) end
    return advance('items',0)
end

-- Bound each hash read by its actual size, independently of site size.
local last = tonumber(call('GET',p..'seq') or 0)
local budget = 128
for n=offset+1,math.min(last,offset+64) do
    local id, item = tostring(n), p..'i:'..n
    local author, root, seq, stamp, price = unpack(call('HMGET',item,'author','root','seq','time','story_paid'))
    if author and root and seq then
        local count = call('HLEN',item..':votes')
        recover(author,tonumber(stamp),'post:'..id,root == id and (tonumber(price) or 4) or 1,n)
        -- A legacy refund could leave a vote behind on a removed comment
        -- that was subsequently restored or moved into a live discussion.
        if count > 0 and count <= 4096 and call('HGET',item,'status') == 'live'
            and call('HGET',p..'i:'..root,'status') == 'live'
            and not call('HGET',item,'hide_revision') and not call('HGET',item,'bodyroot') then
            local rows = call('HGETALL',item..':votes')
            for i=1,#rows,2 do
                local kind, cast, cost, state = string.match(rows[i+1],'^(%a+):(%d+):?(%d*):?(%a*)$')
                if (kind == 'up' or kind == 'down') and (state == 'settled'
                    or (state == '' and not call('ZSCORE',p..'due',id..':'..rows[i]))) then
                    recover(rows[i],tonumber(cast),'vote:'..id,tonumber(cost) or 2,n)
                end
            end
            budget = budget - count
        end
    end
    offset = n
    if budget <= 0 then break end
end
if offset < last then return advance('items',offset) end
return advance('finish',0)
