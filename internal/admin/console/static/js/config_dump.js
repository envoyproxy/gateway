// Resource category toggle functionality
document.addEventListener('DOMContentLoaded', function() {
    // Toggle category sections
    document.addEventListener('click', function(e) {
        if (e.target.closest('.resource-category-header')) {
            const category = e.target.closest('.resource-category');
            category.classList.toggle('collapsed');
        }
    });

    // Search functionality
    const searchInput = document.getElementById('resource-search-input');
    if (searchInput) {
        searchInput.addEventListener('input', function(e) {
            const searchTerm = e.target.value.toLowerCase();
            const categories = document.querySelectorAll('.resource-category');

            categories.forEach(category => {
                const subcategories = category.querySelectorAll('.resource-subcategory');
                let categoryHasVisibleCards = false;
                let categoryTotalVisible = 0;

                subcategories.forEach(subcategory => {
                    const cards = subcategory.querySelectorAll('.resource-card');
                    let subcategoryVisibleCount = 0;

                    cards.forEach(card => {
                        const name = card.querySelector('.resource-card-name')?.textContent.toLowerCase() || '';
                        const namespace = card.querySelector('.resource-card-namespace')?.textContent.toLowerCase() || '';

                        if (!searchTerm || name.includes(searchTerm) || namespace.includes(searchTerm)) {
                            card.style.display = 'block';
                            subcategoryVisibleCount++;
                            categoryHasVisibleCards = true;
                        } else {
                            card.style.display = 'none';
                        }
                    });

                    // Update subcategory count
                    const countSpan = subcategory.querySelector('.resource-count');
                    if (countSpan) {
                        countSpan.textContent = subcategoryVisibleCount;
                    }

                    // Show/hide subcategory based on visible cards
                    if (searchTerm && subcategoryVisibleCount === 0) {
                        subcategory.style.display = 'none';
                    } else {
                        subcategory.style.display = 'block';
                        categoryTotalVisible += subcategoryVisibleCount;
                    }
                });

                // Update category badge count
                const categoryBadge = category.querySelector('.resource-count-badge');
                if (categoryBadge) {
                    categoryBadge.textContent = categoryTotalVisible;
                }

                // Show/hide category based on whether it has visible cards
                if (searchTerm && !categoryHasVisibleCards) {
                    category.style.display = 'none';
                } else {
                    category.style.display = 'block';
                    // Auto-expand categories when searching
                    if (searchTerm && categoryHasVisibleCards) {
                        category.classList.remove('collapsed');
                    }
                }
            });
        });
    }
});
