-- Change the spendable balance and record its actual value in one script.
-- The per-account sequence distinguishes identical events in the same second.
-- References are IDs, public names or empty. Never store text, keys or passes.
local function change(p, now, user, amount, reason, ref)
    local call = redis.call
    local account, history = p..'u:'..user, p..'ledger:'..user
    local balance = call('HINCRBY',account,'balance',amount)
    local seq = call('HINCRBY',account,'tx',1)
    local row = table.concat({seq,now,amount,balance,reason,ref or ''},':')
    call('ZADD',history,seq,row)
    call('ZREMRANGEBYRANK',history,0,-ledgerLimit-1)
    return balance
end
