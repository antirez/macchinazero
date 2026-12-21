-- Change only the byline. Keep story feeds, search, pins and the
-- responses index used by other subscribers. On account retirement
-- the personal indexes and ledger have already been removed.
local function detachItem(p,id,name,alias)
    local call, item = redis.call, p..'i:'..id
    local cid = call('HGET',item,'card')
    if cid then
        local key = p..'card:'..cid
        local raw = call('GET',key)
        if raw then
            local c = cjson.decode(raw)
            c.item,c.root = nil,nil
            call('SET',key,cjson.encode(c))
        end
        call('HDEL',item,'card')
    end
    local root = call('HGET',item,'root')
    local story = root == id
    local answers = p..(story and 'responses:' or 'answers:')..id
    if call('HEXISTS',p..'u:'..name,'created') == 1 then
        if call('ZREM',p..'by:'..name,id) == 1 then
            call('HINCRBY',p..'u:'..name,'accepted',-1)
            if story then call('HINCRBY',p..'u:'..name,'stories',-1) end
        end
        call('ZREM',p..(story and 'by-stories:' or 'by-comments:')..name,id)
        if not story then call('ZREM',p..'activity:'..name,id) end
        local offset = 0
        repeat
            local batch = call('ZRANGE',answers,offset,offset+63)
            if #batch > 0 then
                call('ZREM',p..'replies:'..name,unpack(batch))
                if not story then
                    call('ZREM',p..'direct:'..name,unpack(batch))
                    -- A reply can also carry an independent mention. Leave
                    -- that alert alone, including its current read state.
                    local mentions = call('ZMSCORE',p..'mentions:'..name,unpack(batch))
                    local clear = {}
                    for i,cid in ipairs(batch) do
                        if not mentions[i] then clear[#clear+1] = cid end
                    end
                    if #clear > 0 then call('ZREM',p..'alerts:'..name,unpack(clear)) end
                end
            end
            offset = offset + #batch
        until #batch < 64
        -- The bounded private ledger must no longer link back to this
        -- post. Leave earnings, spending and the running balance alone.
        local ledger = p..'transactions:'..name
        for i,row in ipairs(call('LRANGE',ledger,0,-1)) do
            local kind,ref = string.match(row,':([a-z]+):(%d+)$')
            if ref == id and (kind == 'story' or kind == 'extension' or kind == 'comment' or kind == 'reward') then
                -- The exact posting timestamp would itself be a lookup key.
                local stamp = tonumber(string.match(row,'^%d+:(%d+):'))
                local coarse = string.gsub(row,'^(%d+:)%d+:',function(prefix)
                    return prefix..(stamp - stamp%86400)..':'
                end)
                call('LSET',ledger,i-1,(string.gsub(coarse,':%d+$',':[anonymous]')))
            end
        end
    end
    if not story then call('DEL',answers) end
    call('HSET',item,'author',alias)
    -- A story still needs the shard for its URL and original opening.
    -- Only a comment's replacement contains its complete public content.
    if not story and call('HEXISTS',item,'replacement') == 1 then
        call('ZADD',p..'purge',0,id)
    end
    invalidateItem(p,call('HGET',item,'sub'),root,story)
end

-- Used only when erasing the story itself, never for a byline removal.
local function eraseStory(p,id,sub,terms,now)
    local call, item = redis.call, p..'i:'..id
    removeMentions(p,id)
    unlistStory(p,sub,id,now)
    for word in string.gmatch(call('HGET',item,'terms') or terms,'%S+') do
        call('ZREM',p..'word:'..word,id)
    end
    local link = call('HGET',item,'duplicate')
    if link and call('GET',p..'url:'..link) == id then call('DEL',p..'url:'..link) end
    call('DEL',item..':article')
    call('HDEL',item,'article','story_text','terms','duplicate')
end
