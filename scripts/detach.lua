-- Keep the comment in the discussion and in its parent's replies. Only
-- the relationship with its former author goes away. Account retirement
-- already removed that person's private indexes and ledger.
local function detachComment(p,id,name,alias)
    local call, item = redis.call, p..'i:'..id
    local answers = p..'answers:'..id
    if call('HEXISTS',p..'u:'..name,'created') == 1 then
        if call('ZREM',p..'by:'..name,id) == 1 then
            call('HINCRBY',p..'u:'..name,'accepted',-1)
        end
        call('ZREM',p..'by-comments:'..name,id)
        call('ZREM',p..'activity:'..name,id)
        local offset = 0
        repeat
            local batch = call('ZRANGE',answers,offset,offset+63)
            if #batch > 0 then
                for _,prefix in ipairs({'replies:','direct:'}) do
                    call('ZREM',p..prefix..name,unpack(batch))
                end
                -- A reply can also carry an independent mention. Leave
                -- that alert alone, including its current read state.
                local mentions = call('ZMSCORE',p..'mentions:'..name,unpack(batch))
                local clear = {}
                for i,cid in ipairs(batch) do
                    if not mentions[i] then clear[#clear+1] = cid end
                end
                if #clear > 0 then call('ZREM',p..'alerts:'..name,unpack(clear)) end
            end
            offset = offset + #batch
        until #batch < 64
        -- The bounded private ledger must no longer link back to this
        -- comment. Leave earnings, spending and the running balance alone.
        local ledger = p..'transactions:'..name
        for i,row in ipairs(call('LRANGE',ledger,0,-1)) do
            local kind,ref = string.match(row,':([a-z]+):(%d+)$')
            if ref == id and (kind == 'comment' or kind == 'reward') then
                -- The exact posting timestamp would itself be a lookup key.
                local stamp = tonumber(string.match(row,'^%d+:(%d+):'))
                local coarse = string.gsub(row,'^(%d+:)%d+:',function(prefix)
                    return prefix..(stamp - stamp%86400)..':'
                end)
                call('LSET',ledger,i-1,(string.gsub(coarse,':%d+$',':[anonymous]')))
            end
        end
    end
    call('DEL',answers)
    call('HSET',item,'author',alias)
    -- Edited comments have their complete public text on the primary.
    -- Drop the original shard copy, which could contain personal details.
    if call('HEXISTS',item,'replacement') == 1 then
        call('ZADD',p..'purge',0,id)
    end
    invalidateItem(p,call('HGET',item,'sub'),call('HGET',item,'root'),false)
end
