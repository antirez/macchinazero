-- Charge on click, but only publish the score after the undo window.
-- A pending vote is visible to its voter alone and cannot affect rank.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local function get(k,f) return call('HGET',k,f) end

if op ~= 'settle' and op ~= 'save' and op ~= 'undo'
    and barred(p,user,get(p..'i:'..id,'sub'),now) then return restriction end
if op == 'up' or op == 'down' then
    return castVote(p,now,user,id,op,ARGV[6])
end

-- Mining counts refundable votes. Keep the sum with the pending IDs so
-- both lookup and removal are constant time, including across upgrades
-- where an older vote may never have been included in the sum.
local function releaseVote(name,id,cost)
    local key = p..'voting:'..name
    if call('HDEL',key,id) == 1 and call('HINCRBY',key,'total',-cost) == 0 then
        call('DEL',key)
    end
end

local function refund(name,amount,id,reason,refundTag)
    local key = p..'u:'..name
    if not get(key,'created') then return end
    local cap = earningLimit(key)
    local current = tonumber(get(key,'balance'))
    -- Refund grants in full, even if the vote crossed the earning limit
    -- or the gift arrived while the vote was pending.
    if call('GETDEL',p..'grant-refund:'..refundTag) or current > cap then
        change(p,now,name,amount,reason,id)
    elseif current < cap then
        change(p,now,name,math.min(cap-current,amount),reason,id)
    end
end

local function adjust(item,id,delta)
    local score = call('HINCRBY',item,'score',delta)
    if get(item,'root') == id and visible(p,item) then
        local posted = tonumber(get(item,'time'))
        local feed = feedKey('top',get(item,'sub'))
        -- Only publication and an explicit moderator restore can add a
        -- story to Top. A vote can settle after the story was excluded.
        call('ZADD',p..feed,'XX',storyRank(posted,score,now),id)
        if recordFront(p,feed,id,now) then invalidateFeed(p,feed) end
    end
end

-- Each tier pays four points. Existing stories keep their old 'paid'
-- count. Remember only the votes toward the next point, since downvotes
-- change the public score but must never move a story back a tier.
local function advanceStoryReward(item)
    local paid = tonumber(get(item,'paid') or 0)
    if paid < 4 then return true end
    if paid >= 12 then return false end
    local needed = paid < 8 and 2 or 4
    if call('HINCRBY',item,'reward_progress',1) < needed then return false end
    call('HDEL',item,'reward_progress')
    return true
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
        releaseVote(voter,id,tonumber(cost))
    else
        -- Legacy queue entries are upvotes already in the public score.
        direction, cost = 'up', '2'
    end
    if not visible(p,item) then
        -- An unhidden or merged reply can become visible again. Only
        -- pending votes were never counted and can be cast again.
        if pending then call('HDEL',votes,voter) end
        refund(voter,tonumber(cost),id,'refund',tag)
        return
    end
    if pending then
        local settled = string.gsub(vote,':pending$',':settled')
        call('HSET',votes,voter,settled)
        adjust(item,id,direction == 'up' and 1 or -1)
        -- Includes downvotes and upvotes that earn the author no reward.
        -- The retirement and refund checks above also guard this counter.
        local account = p..'u:'..voter
        call('HINCRBY',account,'spent',cost)
        call('HSET',account,'active',now)
    end
    local author = get(item,'author')
    if direction ~= 'up' or string.match(author,'^ghost%-') or not get(p..'u:'..author,'created') then return end
    local pair = p..'pair:'..voter..':'..author..':'..math.floor(now/86400)
    if tonumber(call('GET',pair) or 0) >= 2 then return end
    -- A capped author still gets the score. Do not consume a payment
    -- from the voter or advance a story tier while no reward is possible.
    local key = p..'u:'..author
    local used = earnedToday(key,now)
    if used >= dailyLimit or tonumber(get(key,'balance')) >= earningLimit(key) then return end
    if get(item,'root') == id and not advanceStoryReward(item) then return end
    -- Partial progress doesn't use up a daily reward.
    call('INCR',pair)
    call('EXPIRE',pair,86400)
    call('HINCRBY',item,'paid',1)
    award(p,now,author,used,1,'reward',id)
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
local live = visible(p,item)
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
-- One free reaction per reader and comment. Go uses these counts when
-- ordering replies. They never change the vote score or trigger a reward.
if op == 'love' or op == 'fun' or op == 'insightful' or op == 'thanks' or op == 'wtf' or op == 'sad' then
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
    if state == 'pending' then releaseVote(user,id,tonumber(paid)) end
    call('HDEL',votes,user)
    call('SET',p..'undo:'..tag..':'..direction,1,'EX',120)
    refund(user,tonumber(paid) or 2,id,'undo',tag)
else
    return '!Invalid vote.'
end
return op
