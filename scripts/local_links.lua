-- Read public targets in one bounded batch. Never return the body of a
-- comment or use a removed story's replacement as a link title.
local p, cutoff = ARGV[1], tonumber(ARGV[2])
local call = redis.call
local rows = {}
local function add(path, id, title)
    rows[#rows+1] = path
    rows[#rows+1] = id
    rows[#rows+1] = title
end
for i=3,#ARGV do
    local path = ARGV[i]
    local kind, name = string.match(path, '^/([^/]+)/([^/]+)$')
    if kind == 'item' then
        local id = name
        for hop=1,8 do
            local item = p..'i:'..id
            if call('HGET',item,'root') ~= id then break end
            local into = call('HGET',item,'into')
            if not into then
                if visible(p,item) then
                    add(path,id,call('HGET',item,'replacement') or '')
                end
                break
            end
            id = into
        end
    elseif kind == 'u' and call('HGET',p..'u:'..name,'created') then
        add(path,0,name)
    elseif kind == 's' or kind == 'modlog' then
        if call('ZSCORE',p..'subs',name) or
           (kind == 's' and tonumber(call('ZSCORE',p..'proposals',name) or 0) > cutoff) then
            add(path,0,'/'..name)
        end
    end
end
return rows
