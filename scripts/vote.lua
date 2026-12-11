-- Charge on click, but only publish the score after the undo window.
-- A pending vote is visible to its voter alone and cannot affect rank.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local function get(k,f) return call('HGET',k,f) end
local function visible(k)
    if get(k,'status') ~= 'live' then return false end
    local root = p..'i:'..get(k,'root')
    local status = get(root,'status')
    local author = get(k,'author')
    if not author or not (string.match(author,'^ghost%-') or get(p..'u:'..author,'created')) then return false end
    return status == 'live' or status == 'discussion'
end
local function earningLimit(key)
    local cap = get(key,'founder') == '1' and 4096 or 255
    return cap - tonumber(get(key,'held') or 0)
end
local function credit(name,amount,id,reason,refundTag)
    local key = p..'u:'..name
    if not get(key,'created') then return end
    local cap = earningLimit(key)
    local current = tonumber(get(key,'balance'))
    -- Refund grants in full, even if the vote crossed the earning limit
    -- or the gift arrived while the vote was pending.
    if refundTag and (call('GETDEL',p..'grant-refund:'..refundTag) or current > cap) then
        change(p,now,name,amount,reason,id)
    elseif current < cap then
        change(p,now,name,math.min(cap-current,amount),reason,id)
    end
end

local function adjust(item,id,delta)
    local score = call('HINCRBY',item,'score',delta)
    if get(item,'root') == id and visible(item) then
        local posted = tonumber(get(item,'time'))
        -- Compare exponentially decaying scores without a periodic rerank.
        local rank = posted + 28800 * math.log(1+math.abs(score)) * (score < 0 and -1 or 1)
        local feed = feedKey('top',get(item,'sub'))
        call('ZADD',p..feed,rank,id)
        if recordFront(p,feed,id,now) then call('INCR',p..'revision') end
    end
end

local function settle(tag)
    local id, voter = string.match(tag,'^(%d+):(.+)$')
    local item = p..'i:'..id
    local votes = item..':votes'
    local vote = get(votes,voter)
    if not vote or string.match(vote,':settled$') then return end
    local direction, cost = string.match(vote,'^(%a+):%d+:(%d+):pending$')
    if direction and not get(p..'u:'..voter,'created') then
        call('HDEL',votes,voter)
        return
    end
    local pending = direction ~= nil
    if pending then
        local settled = string.gsub(vote,':pending$',':settled')
        call('HSET',votes,voter,settled)
    else
        -- Legacy queue entries are upvotes already in the public score.
        direction, cost = 'up', '2'
    end
    if not visible(item) then
        credit(voter,tonumber(cost),id,'refund',tag)
        return
    end
    if pending then
        adjust(item,id,direction == 'up' and 1 or -1)
        -- Only a paid, public vote counts as participation for mining.
        -- Never recreate a retired account while draining the queue.
        local account = p..'u:'..voter
        if get(account,'created') then call('HSET',account,'active',now) end
    end
    local author = get(item,'author')
    if direction ~= 'up' or string.match(author,'^ghost%-') then return end
    local pair = p..'pair:'..voter..':'..author..':'..math.floor(now/86400)
    if tonumber(call('GET',pair) or 0) < 2 and
        (get(item,'root') ~= id or tonumber(get(item,'paid') or 0) < 4) then
        call('INCR',pair)
        call('EXPIRE',pair,86400)
        call('HINCRBY',item,'paid',1)
        credit(author,1,id,'reward')
    end
end

if op == 'settle' then
    local due = call('ZRANGEBYSCORE',p..'due','-inf',now,'LIMIT',0,64)
    for _,tag in ipairs(due) do
        settle(tag)
        call('ZREM',p..'due',tag)
    end
    return tostring(#due)
end

local item = p..'i:'..id
local account = p..'u:'..user
if not get(account,'created') then return '!Sign in first.' end
local live = visible(item)
if not live and op ~= 'undo' then return '!Item unavailable.' end
local author = get(item,'author')
if op == 'save' then
    local saved = p..'saved:'..user
    if call('ZREM',saved,id) == 0 then
        call('ZADD',saved,now,id)
        call('ZREMRANGEBYRANK',saved,0,-1001)
        return 'saved'
    end
    return 'removed'
end

local posted = tonumber(get(item,'time'))
-- A stale Undo can arrive after the item is gone. Never create a
-- vote record or refund without an original item.
if not posted then return 'absent' end
if now-posted >= 1209600 and op ~= 'undo' then return '!Voting is closed.' end
if author == user then return '!You cannot vote on your own post.' end
-- One free reaction per reader and comment. Keep the choice and its
-- counts together, entirely outside the vote, reward and ranking paths.
if op == 'love' or op == 'fun' or op == 'insightful' or op == 'wtf' then
    if get(item,'root') == id then return '!Only comments can receive reactions.' end
    if not get(account,'created') then return '!Sign in first.' end
    local reactions = item..':reactions'
    local old = get(reactions,user)
    if old then call('HINCRBY',item,old,-1) end
    if old == op then
        call('HDEL',reactions,user)
    else
        call('HINCRBY',item,op,1)
        call('HSET',reactions,user,op)
        call('EXPIREAT',reactions,posted+1209720)
    end
    return 'ok'
end

local votes = item..':votes'
local old = get(votes,user)
local tag = id..':'..user
if op == 'undo' then
    if not old then return '!No vote to undo.' end
    local direction, stamp, paid, state = string.match(old,'^(%a+):(%d+):?(%d*):?(%a*)$')
    if not direction then return '!Invalid vote record.' end
    if now >= tonumber(stamp)+60 then return '!The 60-second undo window has closed.' end
    if state == 'settled' then return '!This vote has already settled.' end
    local queued = state == 'pending' or (direction == 'up' and not string.match(author,'^ghost%-'))
    if queued and call('ZREM',p..'due',tag) == 0 then return '!This vote has already settled.' end
    -- Before deferred scoring, even reversible votes had a public score.
    if state == '' then adjust(item,id,direction == 'up' and -1 or 1) end
    call('HDEL',votes,user)
    call('SET',p..'undo:'..tag..':'..direction,1,'EX',120)
    credit(user,tonumber(paid) or 2,id,'undo',tag)
elseif op == 'up' or op == 'down' then
    if old then return '!You already voted.' end
    if call('EXISTS',p..'undo:'..tag..':'..op) == 1 then
        return '!Wait two minutes before repeating a refunded vote.'
    end
    if not get(account,'created') then return '!Sign in first.' end
    local cost = 2
    if op == 'down' then
        if get(item,'root') == id then cost = 3 end
        -- The client confirms a displayed price. Only Redis sets the fee.
        if ARGV[6] ~= tostring(cost) then return '!Check the downvote cost and try again.' end
    end
    local balance = tonumber(get(account,'balance'))
    if balance < cost then return '!This vote costs '..cost..' streetcred.' end
    -- A vote can cross the cap (256 -> 254). Remember its eligibility for
    -- a full refund only through the undo window, without changing roles.
    if balance > earningLimit(account) then call('SET',p..'grant-refund:'..tag,1,'EX',120) end
    change(p,now,user,-cost,op,id)
    call('HSET',votes,user,op..':'..now..':'..cost..':pending')
    call('EXPIREAT',votes,posted+1209720)
    call('ZADD',p..'due',now+60,tag)
else
    return '!Invalid vote.'
end
return op
