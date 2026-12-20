-- Only mining and settled upvotes mint earned streetcred. Keep two fields
-- on the account so neither spending nor trimming receipts resets the cap.
local function earnedToday(key)
    local last = tonumber(redis.call('HGET',key,'earned_day') or 0)
    if last < siteDay then return 0 end
    -- A late request from yesterday cannot reopen yesterday's allowance.
    if last > siteDay then return dailyLimit end
    return tonumber(redis.call('HGET',key,'earned') or 0)
end

-- Read the counter and grant the award within the same Redis script.
-- Only the points actually credited count toward the daily limit.
local function award(p,now,name,used,points,reason,ref)
    local amount = math.min(points,dailyLimit-used)
    if amount <= 0 then return end
    local balance = change(p,now,name,amount,reason,ref)
    redis.call('HSET',p..'u:'..name,'earned_day',siteDay,'earned',used+amount)
    return balance, amount
end
