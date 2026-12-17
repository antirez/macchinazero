local function visible(p,k)
    if redis.call('HGET',k,'status') ~= 'live' then return false end
    local root = p..'i:'..redis.call('HGET',k,'root')
    local status = redis.call('HGET',root,'status')
    local author = redis.call('HGET',k,'author')
    if not author or not (string.match(author,'^ghost%-') or redis.call('HGET',p..'u:'..author,'created')) then return false end
    return status == 'live' or status == 'discussion'
end

local function earningLimit(key)
    local cap = redis.call('HGET',key,'founder') == '1' and 4096 or 255
    return cap - tonumber(redis.call('HGET',key,'held') or 0)
end

-- Both an explicit vote and a resubmitted link use the same eligibility,
-- charge and undo window. No state changes until all checks pass.
local function castVote(p,now,user,id,op,quote)
    local call = redis.call
    local function get(k,f) return call('HGET',k,f) end
    local item, account = p..'i:'..id, p..'u:'..user
    if not get(account,'created') then return '!Sign in first.' end
    if not visible(p,item) then return '!Item unavailable.' end
    local posted = tonumber(get(item,'time'))
    if not posted then return 'absent' end
    if now-posted >= 1209600 then return '!Voting is closed.' end
    if get(item,'author') == user then return '!You cannot vote on your own post.' end
    local votes = item..':votes'
    local old = get(votes,user)
    local tag = id..':'..user
    if old then return '!You already voted.' end
    if call('EXISTS',p..'undo:'..tag..':'..op) == 1 then
        return '!Wait two minutes before repeating a refunded vote.'
    end
    local cost = 2
    if op == 'down' then
        if get(item,'root') == id then cost = 3 end
        -- The client confirms a displayed price. Only Redis sets the fee.
        if quote ~= tostring(cost) then return '!Check the downvote cost and try again.' end
    end
    local balance = tonumber(get(account,'balance'))
    if balance < cost then return 'insufficient:'..cost end
    -- A vote can cross the cap (256 -> 254). Remember its eligibility for
    -- a full refund only through the undo window, without changing roles.
    if balance > earningLimit(account) then call('SET',p..'grant-refund:'..tag,1,'EX',120) end
    change(p,now,user,-cost,op,id)
    local voting = p..'voting:'..user
    call('HSET',voting,id,1)
    call('HINCRBY',voting,'total',cost)
    call('EXPIRE',voting,120)
    call('HSET',votes,user,op..':'..now..':'..cost..':pending')
    call('EXPIREAT',votes,posted+1209720)
    call('ZADD',p..'due',now+60,tag)
    return op
end
